use super::form_modal::FieldSpec;
use super::{FormModalKind, SelectedTicket, StudioWindow};
use gtk4::glib;
use std::rc::Rc;

impl StudioWindow {
    pub(super) fn open_new_ticket_modal(self: &Rc<Self>) {
        self.form_modal_kind.set(FormModalKind::NewTicket);
        self.form_modal.open(
            "New ticket",
            &[
                FieldSpec {
                    label: "TITLE",
                    placeholder: "ticket title",
                    value: "",
                    mono: false,
                    multiline: false,
                },
                FieldSpec {
                    label: "DESCRIPTION (OPTIONAL)",
                    placeholder: "",
                    value: "",
                    mono: false,
                    multiline: true,
                },
            ],
            "Create",
        );
    }

    pub(super) fn open_new_board_modal(self: &Rc<Self>) {
        self.form_modal_kind.set(FormModalKind::NewBoard);
        self.form_modal.open(
            "New board",
            &[
                FieldSpec {
                    label: "NAME",
                    placeholder: "board name",
                    value: "",
                    mono: false,
                    multiline: false,
                },
                FieldSpec {
                    label: "REPOSITORY PATH",
                    placeholder: "/host/path/to/repo",
                    value: "",
                    mono: true,
                    multiline: false,
                },
                FieldSpec {
                    label: "PROJECT DIRECTORY (OPTIONAL)",
                    placeholder: "services/api",
                    value: "",
                    mono: true,
                    multiline: false,
                },
            ],
            "Create",
        );
    }

    pub(super) fn submit_form_modal(self: &Rc<Self>) {
        match self.form_modal_kind.get() {
            FormModalKind::NewTicket => self.submit_new_ticket(),
            FormModalKind::NewBoard => self.submit_new_board(),
        }
    }

    fn submit_new_ticket(self: &Rc<Self>) {
        let values = self.form_modal.values();
        let title = values
            .first()
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        let description = values
            .get(1)
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        if title.is_empty() {
            self.form_modal.show_error("Enter a ticket title.");
            return;
        }
        let target = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else {
                self.form_modal.show_error("Not connected to a server yet.");
                return;
            };
            let projects = st.project_boards();
            let board = st
                .selected_project_filter
                .and_then(|id| projects.iter().find(|b| b.id == id).cloned())
                .or_else(|| st.director_board.clone())
                .or_else(|| projects.first().cloned());
            let Some(board) = board else {
                self.form_modal.show_error("No board is available yet.");
                return;
            };
            let column = st.board_states.get(&board.id).and_then(|bs| {
                bs.columns
                    .iter()
                    .filter(|c| !c.name.trim().eq_ignore_ascii_case("untriaged"))
                    .min_by_key(|c| c.position)
                    .or_else(|| bs.columns.first())
                    .cloned()
            });
            let Some(column) = column else {
                self.form_modal.show_error("That board has no columns yet.");
                return;
            };
            (api, board.id, column.id)
        };
        self.form_modal.set_busy(true);
        let (api, board_id, column_id) = target;
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    api.create_ticket(board_id, column_id, &title, &description)
                        .await
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            match res {
                Ok(Ok(ticket)) => {
                    s.form_modal.close();
                    {
                        let mut st = s.state.borrow_mut();
                        if let Some(bs) = st.board_states.get_mut(&board_id) {
                            if !bs.tickets.iter().any(|t| t.id == ticket.id) {
                                bs.tickets.push(ticket.clone());
                            }
                        }
                    }
                    s.open_ticket(board_id, ticket.id, None);
                    s.refresh_single_board(board_id);
                }
                Ok(Err(err)) => s.form_modal.show_error(&err),
                Err(err) => s.form_modal.show_error(&err.to_string()),
            }
        });
    }

    fn submit_new_board(self: &Rc<Self>) {
        let values = self.form_modal.values();
        let name = values
            .first()
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        let repo_path = values
            .get(1)
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        let project_dir = values
            .get(2)
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        if name.is_empty() {
            self.form_modal.show_error("Enter a board name.");
            return;
        }
        if repo_path.is_empty() {
            self.form_modal.show_error("Enter the repository path.");
            return;
        }
        let Some(api) = self.state.borrow().api.clone() else {
            self.form_modal.show_error("Not connected to a server yet.");
            return;
        };
        self.form_modal.set_busy(true);
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.create_board(&name, &repo_path, &project_dir).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            match res {
                Ok(Ok(board)) => {
                    s.form_modal.close();
                    s.state.borrow_mut().selected_project_filter = Some(board.id);
                    s.refresh_all();
                }
                Ok(Err(err)) => s.form_modal.show_error(&err),
                Err(err) => s.form_modal.show_error(&err.to_string()),
            }
        });
    }

    pub(super) fn archive_selected_ticket(self: &Rc<Self>) {
        let (api, sel) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(sel) = st.selected_ticket.clone() else {
                return;
            };
            (api, sel)
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.archive_ticket(sel.ticket_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if matches!(res, Ok(Ok(()))) {
                let still_selected = s.state.borrow().selected_ticket
                    == Some(SelectedTicket {
                        board_id: sel.board_id,
                        ticket_id: sel.ticket_id,
                    });
                if still_selected {
                    s.close_ticket();
                }
                s.refresh_single_board(sel.board_id);
            }
        });
    }
}
