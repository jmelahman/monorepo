use crate::protocol::{origin_header, resize_message, ws_url};
use futures_util::{SinkExt, StreamExt};
use tokio::sync::mpsc;
use tokio_tungstenite::connect_async;
use tokio_tungstenite::tungstenite::client::IntoClientRequest;
use tokio_tungstenite::tungstenite::http::HeaderValue;
use tokio_tungstenite::tungstenite::Message;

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
    out_tx: mpsc::UnboundedSender<PtyOutput>,
) {
    let url = match ws_url(&server_base, &ws_path) {
        Ok(u) => u,
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(e));
            return;
        }
    };
    let origin = match origin_header(&server_base) {
        Ok(o) => o,
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(e));
            return;
        }
    };

    let mut request = match url.into_client_request() {
        Ok(r) => r,
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(format!("ws request: {e}")));
            return;
        }
    };
    match HeaderValue::from_str(&origin) {
        Ok(val) => {
            request.headers_mut().insert("Origin", val);
        }
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(format!("origin header: {e}")));
            return;
        }
    }

    let (ws_stream, _) = match connect_async(request).await {
        Ok(pair) => pair,
        Err(e) => {
            let _ = out_tx.send(PtyOutput::Closed(connect_error_text(&e)));
            return;
        }
    };

    let (mut writer, mut reader) = ws_stream.split();

    // Send initial terminal size immediately on open (matching PtyTerminal.tsx).
    let init_resize = resize_message(initial_cols, initial_rows);
    if let Err(e) = writer.send(Message::Text(init_resize.into())).await {
        let _ = out_tx.send(PtyOutput::Closed(format!("initial resize failed: {e}")));
        return;
    }

    let read_out_tx = out_tx.clone();
    let read_task = tokio::spawn(async move {
        let mut first_data = true;
        while let Some(msg_res) = reader.next().await {
            match msg_res {
                Ok(Message::Binary(bytes)) => {
                    if read_out_tx
                        .send(output_frame(&mut first_data, bytes.to_vec()))
                        .is_err()
                    {
                        break;
                    }
                }
                Ok(Message::Text(text)) => {
                    if read_out_tx
                        .send(output_frame(&mut first_data, text.as_bytes().to_vec()))
                        .is_err()
                    {
                        break;
                    }
                }
                Ok(Message::Close(_)) => {
                    let _ = read_out_tx.send(PtyOutput::Closed("disconnected".to_string()));
                    break;
                }
                Ok(Message::Ping(_)) | Ok(Message::Pong(_)) | Ok(Message::Frame(_)) => {}
                Err(e) => {
                    let _ = read_out_tx.send(PtyOutput::Closed(format!("read error: {e}")));
                    break;
                }
            }
        }
    });

    while let Some(cmd) = cmd_rx.recv().await {
        match cmd {
            PtyCommand::Input(text) => {
                if writer.send(Message::Text(text.into())).await.is_err() {
                    break;
                }
            }
            PtyCommand::Resize { cols, rows } => {
                let payload = resize_message(cols, rows);
                if writer.send(Message::Text(payload.into())).await.is_err() {
                    break;
                }
            }
            PtyCommand::Close => {
                let _ = writer.send(Message::Close(None)).await;
                break;
            }
        }
    }

    read_task.abort();
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn first_output_frame_is_replay_then_live_data() {
        let mut first = true;
        let replay = output_frame(&mut first, b"\x1bchello".to_vec());
        let live = output_frame(&mut first, b"next".to_vec());
        assert!(matches!(replay, PtyOutput::Replay(ref b) if b == b"\x1bchello"));
        assert!(matches!(live, PtyOutput::Data(ref b) if b == b"next"));
        assert!(!first);
    }
}
