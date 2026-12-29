use crate::protocol::{origin_header, resize_message, ws_url};
use futures_util::{SinkExt, StreamExt};
use tokio::sync::mpsc;
use tokio_tungstenite::connect_async;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::HeaderValue;
use tokio_tungstenite::tungstenite::Message;

/// Bounded output queue between the WebSocket reader task and GTK main loop.
/// When the UI stalls, backpressure suspends socket reads instead of buffering
/// unbounded terminal output in RAM.
pub const PTY_OUT_CHANNEL_CAPACITY: usize = 256;

#[derive(Debug, Clone)]
pub enum PtyCommand {
    Input(String),
    Resize { cols: u16, rows: u16 },
    Close,
}

#[derive(Debug, Clone)]
pub enum PtyOutput {
    /// The first frame from the server: a terminal reset plus the recent
    /// output snapshot replayed on attach.
    Replay(Vec<u8>),
    Data(Vec<u8>),
    Closed(String),
}

/// Classifies the first data frame from a freshly opened PTY WebSocket as the
/// server's replay snapshot. The server writes the replay before registering
/// the connection for live output, so it is always the first data frame.
fn output_frame(first_data: &mut bool, bytes: Vec<u8>) -> PtyOutput {
    if std::mem::replace(first_data, false) {
        PtyOutput::Replay(bytes)
    } else {
        PtyOutput::Data(bytes)
    }
}

/// Explains a failed connect. A 409 is the server refusing an
/// `?attach=existing` agent socket because no agent is running.
fn connect_error_text(e: &tokio_tungstenite::tungstenite::Error) -> String {
    match e {
        tokio_tungstenite::tungstenite::Error::Http(resp) if resp.status().as_u16() == 409 => {
            "no agent is running; opening a ticket doesn't start one".to_string()
        }
        _ => format!("connect failed: {e}"),
    }
}

/// Connects a PTY WebSocket (`GET /ws/boards/{id}/director`, `/ws/boards/{id}/shell`,
/// `/ws/sessions/{id}/pty` or `/ws/sessions/{id}/shell`), sending the `Origin`
/// header required by `CheckSameOrigin` and bridging input/resize/output.
pub async fn run_pty_websocket(
    server_base: String,
    ws_path: String,
    initial_cols: u16,
    initial_rows: u16,
    mut cmd_rx: mpsc::UnboundedReceiver<PtyCommand>,
    out_tx: mpsc::Sender<PtyOutput>,
) {
    let url = match ws_url(&server_base, &ws_path) {
        Ok(u) => u,
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(e)).await;
            return;
        }
    };
    let origin = match origin_header(&server_base) {
        Ok(o) => o,
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(e)).await;
            return;
        }
    };

    let mut request = match url.into_client_request() {
        Ok(r) => r,
        Err(e) => {
            let _ = out_tx
                .send(PtyOutput::Closed(format!("ws request: {e}")))
                .await;
            return;
        }
    };
    match HeaderValue::from_str(&origin) {
        Ok(val) => {
            request.headers_mut().insert("Origin", val);
        }
        Err(e) => {
            let _ = out_tx
                .send(PtyOutput::Closed(format!("origin header: {e}")))
                .await;
            return;
        }
    }

    let (ws_stream, _) = match connect_async(request).await {
        Ok(pair) => pair,
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(connect_error_text(&e))).await;
            return;
        }
    };

    let (mut writer, mut reader) = ws_stream.split();

    // Send initial terminal size immediately on open (matching PtyTerminal.tsx).
    let init_resize = resize_message(initial_cols, initial_rows);
    if let Err(e) = writer.send(Message::Text(init_resize.into())).await {
        let _ = out_tx
            .send(PtyOutput::Closed(format!("initial resize failed: {e}")))
            .await;
        return;
    }

    let read_out_tx = out_tx.clone();
    let mut read_task = tokio::spawn(async move {
        let mut first_data = true;
        while let Some(msg_res) = reader.next().await {
            match msg_res {
                Ok(Message::Binary(bytes)) => {
                    if read_out_tx
                        .send(output_frame(&mut first_data, bytes.to_vec()))
                        .await
                        .is_err()
                    {
                        break;
                    }
                }
                Ok(Message::Text(text)) => {
                    if read_out_tx
                        .send(output_frame(&mut first_data, text.as_bytes().to_vec()))
                        .await
                        .is_err()
                    {
                        break;
                    }
                }
                Ok(Message::Close(_)) => {
                    let _ = read_out_tx
                        .send(PtyOutput::Closed("disconnected".to_string()))
                        .await;
                    break;
                }
                Ok(Message::Ping(_)) | Ok(Message::Pong(_)) | Ok(Message::Frame(_)) => {}
                Err(e) => {
                    let _ = read_out_tx
                        .send(PtyOutput::Closed(format!("read error: {e}")))
                        .await;
                    break;
                }
            }
        }
    });

    loop {
        tokio::select! {
            _ = &mut read_task => {
                // Server closed or errored: release the write half and task
                // immediately instead of idling until `disconnect()` drops `cmd_tx`.
                return;
            }
            cmd = cmd_rx.recv() => {
                match cmd {
                    Some(PtyCommand::Input(text)) => {
                        if writer.send(Message::Text(text.into())).await.is_err() {
                            break;
                        }
                    }
                    Some(PtyCommand::Resize { cols, rows }) => {
                        let payload = resize_message(cols, rows);
                        if writer.send(Message::Text(payload.into())).await.is_err() {
                            break;
                        }
                    }
                    Some(PtyCommand::Close) => {
                        let _ = writer.send(Message::Close(None)).await;
                        break;
                    }
                    None => break,
                }
            }
        }
    }

    read_task.abort();
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;

    #[test]
    fn first_output_frame_is_replay_then_live_data() {
        let mut first = true;
        let replay = output_frame(&mut first, b"\x1bchello".to_vec());
        let live = output_frame(&mut first, b"next".to_vec());
        assert!(matches!(replay, PtyOutput::Replay(ref b) if b == b"\x1bchello"));
        assert!(matches!(live, PtyOutput::Data(ref b) if b == b"next"));
        assert!(!first);
    }

    #[tokio::test]
    async fn run_pty_websocket_exits_when_server_closes_with_cmd_tx_held() {
        let listener = match tokio::net::TcpListener::bind("127.0.0.1:0").await {
            Ok(l) => l,
            Err(e) => panic!("bind: {e}"),
        };
        let addr = match listener.local_addr() {
            Ok(a) => a,
            Err(e) => panic!("local_addr: {e}"),
        };
        let server = tokio::spawn(async move {
            let Ok((stream, _)) = listener.accept().await else {
                return;
            };
            let Ok(mut ws) = tokio_tungstenite::accept_async(stream).await else {
                return;
            };
            let _ = ws.next().await; // initial resize
            let _ = ws.close(None).await;
        });

        let (_cmd_tx, cmd_rx) = mpsc::unbounded_channel();
        let (out_tx, mut out_rx) = mpsc::channel(PTY_OUT_CHANNEL_CAPACITY);
        let result = tokio::time::timeout(
            Duration::from_secs(2),
            run_pty_websocket(
                format!("http://{addr}"),
                "/ws/sessions/1/pty".to_string(),
                80,
                24,
                cmd_rx,
                out_tx,
            ),
        )
        .await;
        assert!(
            result.is_ok(),
            "run_pty_websocket hung after server closed the socket"
        );
        assert!(matches!(out_rx.recv().await, Some(PtyOutput::Closed(_))));
        let _ = server.await;
    }
}
