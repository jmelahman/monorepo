use crate::protocol::{BoardEventEnvelope, SseParser};
use futures_util::StreamExt;
use std::time::Duration;
use tokio::sync::mpsc;

#[derive(Debug, Clone)]
pub enum SseNotification {
    Connected,
    Event(BoardEventEnvelope),
    Disconnected,
}

/// Runs a reconnecting SSE loop for `GET /api/events?boards=...`.
pub async fn run_sse_stream(
    base_url: String,
    board_ids: Vec<i64>,
    tx: mpsc::UnboundedSender<SseNotification>,
) {
    if board_ids.is_empty() {
        return;
    }
    let client = match reqwest::Client::builder().build() {
        Ok(c) => c,
        Err(_) => {
            let _ = tx.send(SseNotification::Disconnected);
            return;
        }
    };
    let boards_param = board_ids
        .iter()
        .map(ToString::to_string)
        .collect::<Vec<_>>()
        .join(",");
    let url = format!(
        "{}/api/events?boards={}",
        base_url.trim_end_matches('/'),
        boards_param
    );

    loop {
        match client
            .get(&url)
            .header("Accept", "text/event-stream")
            .send()
            .await
        {
            Ok(resp) if resp.status().is_success() => {
                if tx.send(SseNotification::Connected).is_err() {
                    return;
                }
                let mut stream = resp.bytes_stream();
                let mut parser = SseParser::default();
                while let Some(chunk_res) = stream.next().await {
                    match chunk_res {
                        Ok(bytes) => {
                            let text = String::from_utf8_lossy(&bytes);
                            for msg in parser.push_chunk(&text) {
                                if msg.event == "ready" {
                                    continue;
                                }
                                if let Ok(env) =
                                    serde_json::from_str::<BoardEventEnvelope>(&msg.data)
                                {
                                    if tx.send(SseNotification::Event(env)).is_err() {
                                        return;
                                    }
                                }
                            }
                        }
                        Err(_) => {
                            let _ = tx.send(SseNotification::Disconnected);
                            break;
                        }
                    }
                }
            }
            Ok(_) | Err(_) => {
                let _ = tx.send(SseNotification::Disconnected);
            }
        }

        if tx.is_closed() {
            return;
        }
        tokio::time::sleep(Duration::from_secs(2)).await;
    }
}
