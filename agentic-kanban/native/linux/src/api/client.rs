mod client_impl;
mod report;

#[derive(Clone)]
pub struct ApiClient {
    http: reqwest::Client,
    base_url: String,
    report_gate: std::sync::Arc<std::sync::Mutex<report::PageLoadReportGate>>,
}
