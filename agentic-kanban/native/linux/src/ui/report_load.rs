// See REGRESSIONS.md: "Native report requests can outlive a connection".
use std::rc::Rc;

#[derive(Default, Clone)]
pub(super) struct Generation(Rc<()>);

impl Generation {
    pub fn advance(&mut self) -> Self {
        *self = Self::default();
        self.clone()
    }

    pub fn matches(&self, other: &Self) -> bool {
        Rc::ptr_eq(&self.0, &other.0)
    }
}

// Dropping the map on reconnect also drops every current request identity.
// A late completion must look up its slot without creating one.
#[derive(Default)]
pub(super) struct Load<T> {
    pub request: Generation,
    pub value: Option<T>,
    pub error: Option<String>,
    /// The server is still preparing the first report.
    pub preparing: bool,
    last_success: Option<String>,
}

impl<T> Load<T> {
    pub fn finish(
        &mut self,
        request: &Generation,
        result: Result<T, String>,
        now: impl FnOnce() -> String,
    ) -> bool {
        if !self.request.matches(request) {
            return false;
        }
        self.preparing = false;
        match result {
            Ok(value) => {
                self.value = Some(value);
                self.last_success = Some(now());
                self.error = None;
            }
            Err(error) => self.error = Some(error),
        }
        true
    }

    /// Records that the server is still preparing the report, so the caller
    /// should ask again soon. A value already loaded stays.
    pub fn wait(&mut self, request: &Generation) -> bool {
        if !self.request.matches(request) {
            return false;
        }
        self.preparing = true;
        self.error = None;
        true
    }

    pub fn warning(&self, name: &str) -> Option<String> {
        self.error.as_ref()?;
        Some(match &self.last_success {
            Some(time) => format!("{name} stale · last successful load {time}"),
            None => format!("Could not load {name}"),
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::HashMap;

    #[test]
    fn reconnect_same_board_and_older_response_last() {
        let mut boards = HashMap::<i64, Load<&str>>::new();
        let a = boards.entry(42).or_default().request.advance();
        boards.clear();
        let b = boards.entry(42).or_default();
        let oldest = b.request.advance();
        let older = b.request.advance();
        let latest = b.request.advance();
        assert!(b.finish(&latest, Ok("B"), || "12:01".into()));
        assert!(!b.finish(&older, Err("timeout".into()), String::new));
        assert!(!b.finish(&oldest, Ok("old B"), String::new));
        assert!(!b.finish(&a, Ok("A"), String::new));
        assert_eq!(b.value, Some("B"));
        assert_eq!(b.warning("Insights"), None);
    }

    #[test]
    fn preparing_is_not_an_error_and_ends_with_the_report() {
        let mut load = Load::default();
        let first = load.request.advance();
        assert!(load.wait(&first));
        assert!(load.preparing);
        assert_eq!(load.warning("Insights"), None);
        let retry = load.request.advance();
        assert!(!load.wait(&first));
        assert!(load.finish(&retry, Ok("report"), String::new));
        assert!(!load.preparing);
        assert_eq!(load.value, Some("report"));
    }

    #[test]
    fn failed_list_and_body_keep_independent_success_times_until_retry() {
        let mut list = Load::default();
        let mut body = Load::default();
        for (load, name, time) in [(&mut list, "list", "12:00"), (&mut body, "body", "12:02")] {
            let first = load.request.advance();
            load.finish(&first, Err("offline".into()), String::new);
            assert_eq!(load.warning(name), Some(format!("Could not load {name}")));
            let ok = load.request.advance();
            load.finish(&ok, Ok("saved"), || time.into());
            let failed = load.request.advance();
            load.finish(&failed, Err("offline".into()), String::new);
            assert_eq!(load.value, Some("saved"));
            assert_eq!(
                load.warning(name),
                Some(format!("{name} stale · last successful load {time}"))
            );
            let retry = load.request.advance();
            load.finish(&retry, Ok("fresh"), String::new);
            assert_eq!(load.warning(name), None);
        }
    }
}
