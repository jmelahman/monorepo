//! Client-side rate limiting for failed native page loads reported to
//! `POST /api/errors`. The reporter deduplicates tickets server-side too, but
//! a page that fails every poll must not send a request every poll.

use std::collections::{HashMap, VecDeque};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use serde_json::json;

use super::ApiClient;

/// The same route+reason is reported at most once per this interval.
const REPORT_DEDUPE_WINDOW: Duration = Duration::from_secs(5 * 60);
/// At most this many distinct reports are sent in one rate window.
const REPORT_RATE_WINDOW: Duration = Duration::from_secs(60);
const REPORT_RATE_LIMIT: usize = 5;
const REPORT_REASON_MAX: usize = 200;

/// Pure time-based gate so dedupe and rate limiting can be tested without a
/// network or sleeping.
#[derive(Default)]
pub(super) struct PageLoadReportGate {
    last_sent: HashMap<String, Instant>,
    recent: VecDeque<Instant>,
}

impl PageLoadReportGate {
    pub fn allow(&mut self, route: &str, reason: &str, now: Instant) -> bool {
        while self
            .recent
            .front()
            .is_some_and(|t| now.saturating_duration_since(*t) >= REPORT_RATE_WINDOW)
        {
            self.recent.pop_front();
        }
        let key = format!("{route}\n{reason}");
        if self
            .last_sent
            .get(&key)
            .is_some_and(|t| now.saturating_duration_since(*t) < REPORT_DEDUPE_WINDOW)
        {
            return false;
        }
        if self.recent.len() >= REPORT_RATE_LIMIT {
            return false;
        }
        if self.last_sent.len() >= 256 {
            self.last_sent
                .retain(|_, t| now.saturating_duration_since(*t) < REPORT_DEDUPE_WINDOW);
        }
        self.last_sent.insert(key, now);
        self.recent.push_back(now);
        true
    }
}

pub(super) fn new_report_gate() -> Arc<Mutex<PageLoadReportGate>> {
    Arc::new(Mutex::new(PageLoadReportGate::default()))
}

/// Keep only a short single-line diagnostic. In particular drop a server
/// response body after an `HTTP <status>: ...` prefix so no board or ticket
/// content is sent with the report.
pub(super) fn sanitize_reason(reason: &str) -> String {
    let first_line = reason.lines().next().unwrap_or("").trim();
    let without_body = if first_line.starts_with("HTTP ") {
        match first_line.split_once(": ") {
            Some((head, _)) if head.starts_with("HTTP ") => head,
            _ => first_line,
        }
    } else {
        first_line
    };
    let mut out: String = without_body.chars().take(REPORT_REASON_MAX).collect();
    if out.is_empty() {
        out.push_str("page load failed");
    }
    out
}

/// `GET /api/insights` answers 503 with `"status":"preparing"` while the
/// first report builds. That is a normal wait, not a failed page load.
fn is_insights_preparing(reason: &str) -> bool {
    let Some((status, body)) = reason.split_once(':') else {
        return false;
    };
    let status = status.trim();
    if status != "HTTP 503" && !status.starts_with("HTTP 503 ") {
        return false;
    }
    #[derive(serde::Deserialize)]
    struct Progress {
        #[serde(default)]
        status: String,
    }
    serde_json::from_str::<Progress>(body.trim()).is_ok_and(|p| p.status == "preparing")
}

impl ApiClient {
    /// Reports a failed page load to `POST /api/errors` with only the route
    /// and a bounded reason. Identical failures are deduplicated and all
    /// reports are rate limited client-side. Best-effort: never surfaces an
    /// error to the UI and never holds a request open beyond the HTTP client's
    /// timeout.
    pub async fn report_page_load_failure(&self, route: &str, reason: &str) {
        if route == "/api/insights" && is_insights_preparing(reason) {
            return;
        }
        let reason = sanitize_reason(reason);
        let allowed = {
            let mut gate = match self.report_gate.lock() {
                Ok(g) => g,
                Err(poisoned) => poisoned.into_inner(),
            };
            gate.allow(route, &reason, Instant::now())
        };
        if !allowed {
            return;
        }
        let body = json!({
            "source": "native",
            "message": reason,
            "meta": { "route": route },
        });
        let _ = self
            .http
            .post(self.url("/api/errors"))
            .json(&body)
            .send()
            .await;
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};

    #[test]
    fn same_failure_is_deduplicated_inside_window_then_reported_again() {
        let mut gate = PageLoadReportGate::default();
        let now = Instant::now();
        assert!(gate.allow("/api/insights", "timed out", now));
        assert!(!gate.allow("/api/insights", "timed out", now + Duration::from_secs(30)));
        assert!(!gate.allow(
            "/api/insights",
            "timed out",
            now + REPORT_DEDUPE_WINDOW - Duration::from_secs(1)
        ));
        assert!(gate.allow("/api/insights", "timed out", now + REPORT_DEDUPE_WINDOW));
    }

    #[test]
    fn distinct_failures_respect_rate_window() {
        let mut gate = PageLoadReportGate::default();
        let now = Instant::now();
        for i in 0..REPORT_RATE_LIMIT {
            assert!(gate.allow("/api/x", &format!("reason-{i}"), now));
        }
        // A distinct reason over the per-window cap is dropped, and not
        // remembered as sent (so it can go through in the next window).
        assert!(!gate.allow("/api/y", "reason-over-cap", now + Duration::from_secs(1)));
        assert!(gate.allow("/api/y", "reason-over-cap", now + REPORT_RATE_WINDOW));
    }

    #[test]
    fn preparing_insights_reason_is_not_reported() {
        let preparing = r#"HTTP 503 Service Unavailable: {"error":"Insights report is being prepared","status":"preparing"}"#;
        assert!(is_insights_preparing(preparing));
        assert!(is_insights_preparing(
            r#"HTTP 503: {"error":"Insights report is being prepared","status":"preparing"}"#
        ));
        assert!(!is_insights_preparing(r#"HTTP 503: {"error":"down"}"#));
        assert!(!is_insights_preparing(
            r#"HTTP 500: {"status":"preparing"}"#
        ));
    }

    #[test]
    fn reason_sanitizer_drops_response_bodies_and_newlines() {
        assert_eq!(
            sanitize_reason("HTTP 500 Internal Server Error: secret board title\nsecond line"),
            "HTTP 500 Internal Server Error"
        );
        assert_eq!(
            sanitize_reason("GET /api/insights: connection refused\nmore"),
            "GET /api/insights: connection refused"
        );
        assert_eq!(sanitize_reason("   "), "page load failed");
    }

    fn serve_report_request() -> (String, std::sync::mpsc::Receiver<String>) {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let (tx, rx) = std::sync::mpsc::channel();
        std::thread::spawn(move || {
            let (mut conn, _) = listener.accept().unwrap();
            let mut request = Vec::new();
            let mut buf = [0u8; 4096];
            loop {
                let n = conn.read(&mut buf).unwrap_or(0);
                if n == 0 {
                    break;
                }
                request.extend_from_slice(&buf[..n]);
                let text = String::from_utf8_lossy(&request);
                if let Some(end) = text.find("\r\n\r\n") {
                    let len = text[..end]
                        .lines()
                        .find_map(|line| {
                            let (k, v) = line.split_once(':')?;
                            k.eq_ignore_ascii_case("content-length")
                                .then(|| v.trim().parse::<usize>().ok())
                                .flatten()
                        })
                        .unwrap_or(0);
                    if request.len() >= end + 4 + len {
                        break;
                    }
                }
            }
            let text = String::from_utf8_lossy(&request).to_string();
            let _ = tx.send(text);
            let resp = "HTTP/1.1 204 No Content\r\nContent-Length: 0\r\nConnection: close\r\n\r\n";
            let _ = conn.write_all(resp.as_bytes());
        });
        (format!("http://{addr}"), rx)
    }

    #[tokio::test]
    async fn reports_only_route_and_reason_to_errors_endpoint() {
        let (base, requests) = serve_report_request();
        let api = ApiClient::new(base).unwrap();
        api.report_page_load_failure("/api/insights", "HTTP 502 Bad Gateway: board content")
            .await;
        let raw = requests.recv_timeout(Duration::from_secs(2)).unwrap();
        let (headers, body) = raw.split_once("\r\n\r\n").unwrap();
        assert!(headers.starts_with("POST /api/errors "), "{headers}");
        let payload: serde_json::Value = serde_json::from_str(body).unwrap();
        let obj = payload.as_object().unwrap();
        assert_eq!(obj.len(), 3, "{payload}");
        assert_eq!(payload["source"], "native");
        assert_eq!(payload["message"], "HTTP 502 Bad Gateway");
        assert_eq!(payload["meta"]["route"], "/api/insights");
        assert_eq!(payload["meta"].as_object().unwrap().len(), 1);
        assert!(!body.contains("board content"), "{body}");
    }

    fn mock_response(status: &str, body: &str) -> String {
        format!(
            "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
            body.len()
        )
    }

    fn read_request(conn: &mut std::net::TcpStream) -> String {
        let mut request = Vec::new();
        let mut buf = [0u8; 4096];
        loop {
            let n = conn.read(&mut buf).unwrap_or(0);
            if n == 0 {
                break;
            }
            request.extend_from_slice(&buf[..n]);
            let text = String::from_utf8_lossy(&request);
            if let Some(end) = text.find("\r\n\r\n") {
                let len = text[..end]
                    .lines()
                    .find_map(|line| {
                        let (k, v) = line.split_once(':')?;
                        k.eq_ignore_ascii_case("content-length")
                            .then(|| v.trim().parse::<usize>().ok())
                            .flatten()
                    })
                    .unwrap_or(0);
                if request.len() >= end + 4 + len {
                    break;
                }
            }
        }
        String::from_utf8_lossy(&request).to_string()
    }

    fn serve_responses(
        responses: Vec<String>,
    ) -> (
        String,
        std::sync::mpsc::Receiver<String>,
        std::sync::mpsc::Sender<()>,
        std::thread::JoinHandle<()>,
    ) {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        listener.set_nonblocking(true).unwrap();
        let (tx, rx) = std::sync::mpsc::channel();
        let (stop_tx, stop_rx) = std::sync::mpsc::channel::<()>();
        let handle = std::thread::spawn(move || {
            let mut responses = responses.into_iter();
            loop {
                match stop_rx.try_recv() {
                    Ok(()) | Err(std::sync::mpsc::TryRecvError::Disconnected) => break,
                    Err(std::sync::mpsc::TryRecvError::Empty) => {}
                }
                match listener.accept() {
                    Ok((mut conn, _)) => {
                        let _ = conn.set_nonblocking(false);
                        let request = read_request(&mut conn);
                        let _ = tx.send(request);
                        let resp = responses.next().unwrap_or_else(|| {
                            "HTTP/1.1 204 No Content\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                                .to_string()
                        });
                        let _ = conn.write_all(resp.as_bytes());
                    }
                    Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                        std::thread::sleep(Duration::from_millis(5));
                    }
                    Err(_) => break,
                }
            }
        });
        (format!("http://{addr}"), rx, stop_tx, handle)
    }

    #[tokio::test]
    async fn preparing_insights_wait_is_not_reported() {
        let (base, requests, stop, handle) = serve_responses(vec![mock_response(
            "503 Service Unavailable",
            r#"{"error":"Insights report is being prepared","status":"preparing"}"#,
        )]);
        let api = ApiClient::new(base).unwrap();
        let result = api.insights(&[], 24).await;
        assert_eq!(result, Ok(None));
        let raw = r#"HTTP 503 Service Unavailable: {"error":"Insights report is being prepared","status":"preparing"}"#;
        api.report_page_load_failure("/api/insights", raw).await;
        let got = requests.recv_timeout(Duration::from_secs(2)).unwrap();
        assert!(got.starts_with("GET /api/insights?hours=24 "), "{got}");
        assert!(
            requests.recv_timeout(Duration::from_millis(200)).is_err(),
            "preparing Insights wait must not be reported"
        );
        drop(stop);
        let _ = handle.join();
    }

    #[tokio::test]
    async fn real_insights_failure_is_reported() {
        let (base, requests, stop, handle) = serve_responses(vec![
            mock_response("503 Service Unavailable", r#"{"error":"boom"}"#),
            mock_response("204 No Content", ""),
        ]);
        let api = ApiClient::new(base).unwrap();
        let result = api.insights(&[], 24).await;
        let Err(reason) = result else {
            panic!("expected Insights failure, got {result:?}");
        };
        api.report_page_load_failure("/api/insights", &reason).await;
        let first = requests.recv_timeout(Duration::from_secs(2)).unwrap();
        assert!(first.starts_with("GET /api/insights?hours=24 "), "{first}");
        let second = requests.recv_timeout(Duration::from_secs(2)).unwrap();
        let (headers, body) = second.split_once("\r\n\r\n").unwrap();
        assert!(headers.starts_with("POST /api/errors "), "{headers}");
        let payload: serde_json::Value = serde_json::from_str(body).unwrap();
        assert_eq!(payload["message"], "HTTP 503");
        assert_eq!(payload["meta"]["route"], "/api/insights");
        drop(stop);
        let _ = handle.join();
    }
}
