//! Finds OSC 52 clipboard writes in PTY output.
//!
//! VTE ignores OSC 52 (`ESC ] 52 ; Pc ; base64 BEL`), but it is how programs
//! inside a session copy: agents run in a bwrap sandbox with no Wayland or X
//! socket, so `wl-copy`/`xclip` can't reach the desktop, and Claude Code's
//! fullscreen renderer turns on mouse tracking, so a plain drag selects in
//! Claude Code (which then copies with OSC 52) rather than in VTE. The native
//! client scans live output for these writes and puts the text on the GDK
//! clipboard itself. Queries (`Pc ; ?`) are never answered: a session must not
//! read the user's clipboard. See REGRESSIONS.md: "VTE drops OSC 52, the only
//! way a session can copy".

/// Largest base64 payload accepted, so a runaway OSC can't grow without bound.
const MAX_PAYLOAD: usize = 8 * 1024 * 1024;

const PREFIX: &[u8] = b"52;";

/// One clipboard write requested by the program in the terminal.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ClipboardWrite {
    /// Write the CLIPBOARD selection (`c`, or no selection named).
    pub clipboard: bool,
    /// Write the PRIMARY selection (`p` or `s`).
    pub primary: bool,
    pub text: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum State {
    Ground,
    Esc,
    Osc,
    /// Saw ESC inside an OSC: `\` ends it (ST), anything else aborts it.
    OscEsc,
}

/// Streaming scanner: output arrives in arbitrary chunks, so a sequence may be
/// split across calls to [`Osc52Scanner::feed`].
#[derive(Debug)]
pub struct Osc52Scanner {
    state: State,
    body: Vec<u8>,
    /// False once the OSC is known not to be a usable OSC 52.
    keep: bool,
}

impl Default for Osc52Scanner {
    fn default() -> Self {
        Self::new()
    }
}

impl Osc52Scanner {
    pub fn new() -> Self {
        Self {
            state: State::Ground,
            body: Vec::new(),
            keep: false,
        }
    }

    /// Scans a chunk of PTY output and returns any clipboard writes it
    /// completes. The bytes are not changed; the caller still feeds them to
    /// VTE, which discards OSC 52 itself.
    pub fn feed(&mut self, bytes: &[u8]) -> Vec<ClipboardWrite> {
        let mut writes = Vec::new();
        for &b in bytes {
            self.step(b, &mut writes);
        }
        writes
    }

    fn step(&mut self, b: u8, writes: &mut Vec<ClipboardWrite>) {
        match self.state {
            State::Ground => {
                if b == 0x1b {
                    self.state = State::Esc;
                }
            }
            State::Esc => self.after_esc(b),
            State::Osc => match b {
                0x07 => {
                    self.finish(writes);
                    self.state = State::Ground;
                }
                0x1b => self.state = State::OscEsc,
                // CAN and SUB abort any escape sequence.
                0x18 | 0x1a => self.abort(),
                _ => self.push(b),
            },
            State::OscEsc => {
                if b == b'\\' {
                    self.finish(writes);
                    self.state = State::Ground;
                } else {
                    // The ESC began a new sequence instead.
                    self.abort();
                    self.after_esc(b);
                }
            }
        }
    }

    fn after_esc(&mut self, b: u8) {
        match b {
            b']' => {
                self.state = State::Osc;
                self.body.clear();
                self.keep = true;
            }
            0x1b => self.state = State::Esc,
            _ => self.state = State::Ground,
        }
    }

    fn push(&mut self, b: u8) {
        if !self.keep {
            return;
        }
        self.body.push(b);
        let n = self.body.len();
        if (n <= PREFIX.len() && self.body[..] != PREFIX[..n]) || n > MAX_PAYLOAD {
            self.keep = false;
            self.body = Vec::new();
        }
    }

    fn abort(&mut self) {
        self.state = State::Ground;
        self.keep = false;
        self.body.clear();
    }

    fn finish(&mut self, writes: &mut Vec<ClipboardWrite>) {
        if self.keep {
            if let Some(write) = parse_body(&self.body) {
                writes.push(write);
            }
        }
        self.keep = false;
        self.body.clear();
    }
}

/// Parses an OSC body (`52;Pc;Pd`) into a write. Queries, empty or invalid
/// payloads and non-text payloads give `None`.
fn parse_body(body: &[u8]) -> Option<ClipboardWrite> {
    let rest = body.strip_prefix(PREFIX)?;
    let split = rest.iter().position(|&b| b == b';')?;
    let (selection, data) = (&rest[..split], &rest[split + 1..]);
    if data.is_empty() || data == b"?" {
        return None;
    }
    if !data
        .iter()
        .all(|&b| b.is_ascii_alphanumeric() || matches!(b, b'+' | b'/' | b'='))
    {
        return None;
    }
    let primary = selection.iter().any(|&b| matches!(b, b'p' | b's'));
    let clipboard = selection.is_empty() || selection.contains(&b'c');
    if !primary && !clipboard {
        return None;
    }
    let data = std::str::from_utf8(data).ok()?;
    let decoded = gtk4::glib::base64_decode(data);
    let text = String::from_utf8(decoded).ok()?;
    if text.is_empty() {
        return None;
    }
    Some(ClipboardWrite {
        clipboard,
        primary,
        text,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn clip(text: &str) -> ClipboardWrite {
        ClipboardWrite {
            clipboard: true,
            primary: false,
            text: text.to_string(),
        }
    }

    #[test]
    fn finds_writes_ended_by_bel_or_st() {
        let mut s = Osc52Scanner::new();
        // "hi" and "kanban ticket show x"
        assert_eq!(s.feed(b"before\x1b]52;c;aGk=\x07after"), vec![clip("hi")]);
        assert_eq!(
            s.feed(b"\x1b]52;c;a2FuYmFuIHRpY2tldCBzaG93IHg=\x1b\\"),
            vec![clip("kanban ticket show x")]
        );
    }

    #[test]
    fn a_write_split_across_chunks_is_still_found() {
        let mut s = Osc52Scanner::new();
        let seq = b"\x1b]52;c;aGVsbG8gd29ybGQ=\x1b\\";
        let mut writes = Vec::new();
        for chunk in seq.chunks(3) {
            writes.extend(s.feed(chunk));
        }
        assert_eq!(writes, vec![clip("hello world")]);
    }

    #[test]
    fn selection_names_choose_clipboard_or_primary() {
        let mut s = Osc52Scanner::new();
        let w = s.feed(b"\x1b]52;;aGk=\x07");
        assert_eq!(w, vec![clip("hi")]);
        let w = s.feed(b"\x1b]52;p;aGk=\x07");
        assert!(w[0].primary && !w[0].clipboard);
        let w = s.feed(b"\x1b]52;cp;aGk=\x07");
        assert!(w[0].primary && w[0].clipboard);
        // Cut buffers alone have nowhere to go.
        assert!(s.feed(b"\x1b]52;0;aGk=\x07").is_empty());
    }

    #[test]
    fn queries_and_bad_payloads_are_ignored() {
        let mut s = Osc52Scanner::new();
        assert!(s.feed(b"\x1b]52;c;?\x07").is_empty());
        assert!(s.feed(b"\x1b]52;c;\x07").is_empty());
        assert!(s.feed(b"\x1b]52;c;not base64!\x07").is_empty());
        // Invalid UTF-8 (0xff 0xfe).
        assert!(s.feed(b"\x1b]52;c;//4=\x07").is_empty());
    }

    #[test]
    fn other_oscs_and_aborted_sequences_do_not_copy() {
        let mut s = Osc52Scanner::new();
        assert!(s.feed(b"\x1b]0;title\x07\x1b]8;;http://x\x1b\\").is_empty());
        assert!(s.feed(b"\x1b]520;c;aGk=\x07").is_empty());
        // CAN aborts, and a new escape inside the OSC aborts it too.
        assert!(s.feed(b"\x1b]52;c;aGk=\x18\x07").is_empty());
        assert!(s.feed(b"\x1b]52;c;aGk=\x1b[0m\x07").is_empty());
        // The scanner recovers for the next write.
        assert_eq!(s.feed(b"\x1b]52;c;aGk=\x07"), vec![clip("hi")]);
    }

    #[test]
    fn an_esc_aborting_an_osc_can_start_the_next_one() {
        let mut s = Osc52Scanner::new();
        assert_eq!(s.feed(b"\x1b]0;title\x1b]52;c;aGk=\x07"), vec![clip("hi")]);
    }
}
