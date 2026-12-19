#[cfg(test)]
mod tests {
    use crate::api::*;

    #[test]
    fn api_version_mismatch_compares_both_ways() {
        assert_eq!(ApiVersionMismatch::check(API_VERSION, API_VERSION), None);
        assert_eq!(
            ApiVersionMismatch::check(1, 2),
            Some(ApiVersionMismatch::ServerOlder {
                server: 1,
                client: 2
            })
        );
        assert_eq!(
            ApiVersionMismatch::check(3, 2),
            Some(ApiVersionMismatch::ServerNewer {
                server: 3,
                client: 2
            })
        );
    }

    #[test]
    fn api_version_message_says_what_to_do() {
        let info = ServerInfo {
            version: "v1.2.3".into(),
            commit: "abc".into(),
            api_version: 1,
        };
        let older = ApiVersionMismatch::check(1, 2).unwrap().message(&info);
        assert!(
            older.starts_with("Server is older than this app"),
            "{older}"
        );
        assert!(older.contains("deploy master"), "{older}");
        assert!(older.contains("v1.2.3"), "{older}");
        let newer = ApiVersionMismatch::check(3, 2)
            .unwrap()
            .message(&ServerInfo::default());
        assert!(newer.contains("rebuild the app"), "{newer}");
        assert!(!newer.contains("build ,"), "{newer}");
    }

    /// Serves one HTTP response on a loopback port and returns its base URL.
    fn serve_once(body: &'static str) -> String {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        std::thread::spawn(move || {
            let (mut conn, _) = listener.accept().unwrap();
            let mut buf = [0u8; 4096];
            let _ = conn.read(&mut buf);
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = conn.write_all(resp.as_bytes());
        });
        format!("http://{addr}")
    }

    #[tokio::test]
    async fn an_older_server_without_api_version_is_reported_older() {
        // What /api/version returned before servers reported an API version.
        let base = serve_once(r#"{"version":"v0.9.0","commit":"deadbeefcafe"}"#);
        let info = ApiClient::new(base).unwrap().server_info().await.unwrap();
        assert_eq!(info.api_version, 0);
        let banner = api_version_banner(Some(&info)).unwrap();
        assert!(
            banner.starts_with("Server is older than this app"),
            "{banner}"
        );
        assert!(banner.contains("deploy master"), "{banner}");
        assert!(banner.contains("v0.9.0"), "{banner}");
    }

    #[tokio::test]
    async fn a_matching_server_is_no_mismatch() {
        let body: &'static str = Box::leak(
            format!(r#"{{"version":"dev","commit":"x","api_version":{API_VERSION}}}"#)
                .into_boxed_str(),
        );
        let info = ApiClient::new(serve_once(body))
            .unwrap()
            .server_info()
            .await
            .unwrap();
        assert_eq!(api_version_banner(Some(&info)), None);
        assert_eq!(api_version_banner(None), None);
    }
}
