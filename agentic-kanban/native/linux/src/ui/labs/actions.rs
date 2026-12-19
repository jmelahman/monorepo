use crate::ui::StudioWindow;
use gtk4::glib;
use std::rc::Rc;

impl StudioWindow {
    pub(crate) fn trigger_active_lab_render(self: &Rc<Self>) {
        let (api, board_id, lab_name, values) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let Some((bid, name)) = st.labs_selected.clone() else {
                return;
            };
            if st.lab_run_submitting {
                return;
            }
            let values = st
                .lab_param_values
                .get(&(bid, name.clone()))
                .cloned()
                .unwrap_or_default();
            st.lab_run_submitting = true;
            st.lab_run_error = None;
            (api, bid, name, values)
        };

        self.render_labs_page();

        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.run_lab(board_id, &lab_name, &values, None).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            {
                let mut st = s.state.borrow_mut();
                st.lab_run_submitting = false;
                match res {
                    Ok(Ok(job)) => {
                        let jobs = st.jobs_by_board.entry(board_id).or_default();
                        jobs.retain(|j| j.id != job.id);
                        jobs.push(job);
                    }
                    Ok(Err(err)) => {
                        st.lab_run_error = Some(err);
                    }
                    Err(err) => {
                        st.lab_run_error = Some(err.to_string());
                    }
                }
            }
            s.render_labs_page();
            s.refresh_board_jobs(board_id);
        });
    }
}
