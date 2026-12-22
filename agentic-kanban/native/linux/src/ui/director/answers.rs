//! What the "Waiting on you" column knows about answers: the text typed, the
//! sends in flight, and the last answer, which stays on screen until dismissed.
//! Kept apart from the widgets so a rebuild of the column loses none of it.

use std::collections::{HashMap, HashSet};
use std::time::{Duration, Instant};

use crate::api::InboxItem;

/// Telling one question from the next one asked on the same ticket.
type Key = (i64, String, String);

/// A second click this soon after the answer arrived is the tail of a
/// double-click, not a press of "Next question".
const DOUBLE_CLICK: Duration = Duration::from_millis(400);

#[derive(Debug, Clone)]
pub struct Answered {
    pub item: InboxItem,
    pub answer: String,
    /// False when the answer was saved but no director was told.
    pub delivered: bool,
    at: Instant,
}

/// What the open ticket shows about its question.
#[derive(Debug, Clone)]
pub enum TicketCard {
    Open(InboxItem),
    Answered(Answered),
}

#[derive(Debug, Default)]
pub struct AnswerState {
    drafts: HashMap<Key, String>,
    sending: HashSet<Key>,
    failed: HashMap<Key, &'static str>,
    /// Answered questions, so a poll that started earlier can't bring one back.
    settled: HashSet<Key>,
    answered: Option<Answered>,
    revision: u64,
}

fn key(item: &InboxItem) -> Key {
    (item.board_id, item.slug.clone(), item.asked.clone())
}

fn error_message(err: &str, failed: &'static str) -> &'static str {
    if err.contains("no open question") {
        "That question was already closed."
    } else {
        failed
    }
}

impl AnswerState {
    /// Changes whenever the column has to be drawn again.
    pub fn revision(&self) -> u64 {
        self.revision
    }

    pub fn set_draft(&mut self, item: &InboxItem, text: &str) {
        self.drafts.insert(key(item), text.to_string());
    }

    pub fn draft(&self, item: &InboxItem) -> &str {
        self.drafts.get(&key(item)).map_or("", String::as_str)
    }

    /// Claims a question for sending. False when it is already on its way or
    /// answered, so the caller must not send.
    pub fn begin(&mut self, item: &InboxItem) -> bool {
        let k = key(item);
        if self.settled.contains(&k) || !self.sending.insert(k.clone()) {
            return false;
        }
        self.failed.remove(&k);
        self.revision += 1;
        true
    }

    pub fn is_sending(&self, item: &InboxItem) -> bool {
        self.sending.contains(&key(item))
    }

    pub fn failure(&self, item: &InboxItem) -> Option<&'static str> {
        self.failed.get(&key(item)).copied()
    }

    /// Records how a send ended. A failure keeps the draft.
    pub fn finish(
        &mut self,
        item: InboxItem,
        answer: String,
        result: Result<bool, String>,
        now: Instant,
    ) {
        let k = key(&item);
        // Nothing in flight: the connection changed and this state was reset.
        if !self.sending.remove(&k) {
            return;
        }
        match result {
            Ok(delivered) => {
                self.drafts.remove(&k);
                self.settled.insert(k);
                self.answered = Some(Answered {
                    item,
                    answer,
                    delivered,
                    at: now,
                });
            }
            Err(err) => {
                let message = error_message(&err, "Your answer was not sent. Please try again.");
                self.failed.insert(k, message);
            }
        }
        self.revision += 1;
    }

    /// Records how a dismissal ended. There is no answer to confirm.
    pub fn finish_dismiss(&mut self, item: &InboxItem, result: Result<(), String>) {
        let k = key(item);
        if !self.sending.remove(&k) {
            return;
        }
        match result {
            Ok(()) => {
                self.drafts.remove(&k);
                self.settled.insert(k);
            }
            Err(err) => {
                let message =
                    error_message(&err, "The question was not dismissed. Please try again.");
                self.failed.insert(k, message);
            }
        }
        self.revision += 1;
    }

    pub fn answered(&self) -> Option<&Answered> {
        self.answered.as_ref()
    }

    /// Puts the confirmation away. False when the click is too soon after it
    /// appeared to have been meant.
    pub fn dismiss(&mut self, now: Instant) -> bool {
        match &self.answered {
            Some(a) if now.duration_since(a.at) >= DOUBLE_CLICK => {
                self.answered = None;
                self.revision += 1;
                true
            }
            _ => false,
        }
    }

    /// The card for one ticket: the confirmation of its answer until that is
    /// dismissed, otherwise its open question.
    pub fn ticket_card(
        &self,
        inbox: &[InboxItem],
        board_id: i64,
        slug: &str,
    ) -> Option<TicketCard> {
        let here = |item: &InboxItem| item.board_id == board_id && item.slug == slug;
        if let Some(answered) = self.answered.as_ref().filter(|a| here(&a.item)) {
            return Some(TicketCard::Answered(answered.clone()));
        }
        self.open(inbox)
            .into_iter()
            .find(|item| here(item))
            .map(|item| TicketCard::Open(item.clone()))
    }

    /// The inbox without the questions already answered here.
    pub fn open<'a>(&self, inbox: &'a [InboxItem]) -> Vec<&'a InboxItem> {
        inbox
            .iter()
            .filter(|item| !self.settled.contains(&key(item)))
            .collect()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn item(slug: &str, asked: &str) -> InboxItem {
        InboxItem {
            board_id: 1,
            project_label: "api".into(),
            slug: slug.into(),
            title: slug.into(),
            question: "Red or blue?".into(),
            options: Vec::new(),
            recommended: None,
            asked: asked.into(),
        }
    }

    #[test]
    fn a_second_send_is_refused_while_the_first_is_out() {
        let mut st = AnswerState::default();
        let q = item("colour", "1");
        assert!(st.begin(&q));
        assert!(!st.begin(&q));
        assert!(st.is_sending(&q));
        st.finish(q.clone(), "Red".into(), Ok(true), Instant::now());
        assert!(!st.is_sending(&q));
        assert!(!st.begin(&q), "an answered question is not sent again");
    }

    #[test]
    fn a_failed_send_keeps_the_text_and_says_so_plainly() {
        let mut st = AnswerState::default();
        let q = item("colour", "1");
        st.set_draft(&q, "Ship it");
        assert!(st.begin(&q));
        st.finish(
            q.clone(),
            "Ship it".into(),
            Err("HTTP 500: boom".into()),
            Instant::now(),
        );
        assert_eq!(st.draft(&q), "Ship it");
        assert_eq!(
            st.failure(&q),
            Some("Your answer was not sent. Please try again.")
        );
        assert!(st.answered().is_none());
        assert!(st.begin(&q), "it can be tried again");
        assert_eq!(st.failure(&q), None);
    }

    #[test]
    fn an_answer_is_confirmed_until_dismissed() {
        let mut st = AnswerState::default();
        let (q, other) = (item("colour", "1"), item("size", "1"));
        let inbox = [q.clone(), other.clone()];
        let now = Instant::now();
        st.set_draft(&q, "Red");
        assert!(st.begin(&q));
        st.finish(q.clone(), "Red".into(), Ok(false), now);

        let answered = st.answered().expect("confirmation");
        assert_eq!(answered.answer, "Red");
        assert!(!answered.delivered);
        assert_eq!(st.draft(&q), "");
        assert_eq!(st.open(&inbox), vec![&other]);

        assert!(!st.dismiss(now + Duration::from_millis(100)));
        assert!(st.dismiss(now + Duration::from_secs(1)));
        assert!(st.answered().is_none());
        // The same ticket asking again is a new question.
        let again = item("colour", "2");
        assert_eq!(st.open(std::slice::from_ref(&again)), vec![&again]);
    }

    #[test]
    fn each_board_answers_its_own_question_from_the_inbox_and_the_ticket() {
        // A second repo's board and a root board, with the same slug.
        let on = |board_id| InboxItem {
            board_id,
            ..item("colour", "1")
        };
        let (second, root) = (on(2), on(3));
        let inbox = [second.clone(), root.clone()];
        let mut st = AnswerState::default();
        let mut now = Instant::now();
        let shown = |st: &AnswerState, board_id| st.ticket_card(&inbox, board_id, "colour");

        for (q, other) in [(&second, &root), (&root, &second)] {
            assert!(matches!(shown(&st, q.board_id), Some(TicketCard::Open(i)) if i == *q));
            st.set_draft(q, "Red");
            assert_eq!(st.draft(other), "");
            assert!(st.begin(q));
            assert!(!st.is_sending(other));
            st.finish(q.clone(), "Red".into(), Ok(true), now);
            assert!(!st.open(&inbox).contains(&q));
            assert!(
                matches!(shown(&st, q.board_id), Some(TicketCard::Answered(a)) if a.item == *q)
            );
            now += Duration::from_secs(1);
            assert!(st.dismiss(now));
            assert!(
                shown(&st, q.board_id).is_none(),
                "a stale poll cannot bring it back"
            );
        }
        assert!(st.ticket_card(&inbox, 1, "colour").is_none());
    }

    #[test]
    fn a_dismissed_question_goes_without_a_confirmation() {
        let mut st = AnswerState::default();
        let q = item("colour", "1");
        assert!(st.begin(&q));
        st.finish_dismiss(&q, Err("HTTP 500: boom".into()));
        assert_eq!(
            st.failure(&q),
            Some("The question was not dismissed. Please try again.")
        );
        assert!(st.begin(&q));
        st.finish_dismiss(&q, Ok(()));
        assert!(st.answered().is_none());
        assert!(st.open(std::slice::from_ref(&q)).is_empty());
    }

    #[test]
    fn a_reply_after_a_reset_is_dropped() {
        let mut st = AnswerState::default();
        st.finish(item("colour", "1"), "Red".into(), Ok(true), Instant::now());
        assert!(st.answered().is_none());
    }
}
