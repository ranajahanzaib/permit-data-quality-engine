use axum::{
    extract::{MatchedPath, Request},
    http::HeaderMap,
    middleware::Next,
    response::{IntoResponse, Response},
};
use opentelemetry::{global, propagation::Extractor, trace::TracerProvider as _};
use opentelemetry_sdk::{Resource, propagation::TraceContextPropagator, trace::SdkTracerProvider};
use prometheus::{Encoder, HistogramOpts, HistogramVec, TextEncoder};
use std::{env, sync::OnceLock, time::Instant};
use tracing::Instrument;
use tracing_opentelemetry::OpenTelemetrySpanExt;
use tracing_subscriber::prelude::*;

pub fn init() -> Result<Option<SdkTracerProvider>, Box<dyn std::error::Error>> {
    global::set_text_map_propagator(TraceContextPropagator::new());
    if env::var("OTEL_EXPORTER_OTLP_ENDPOINT")
        .unwrap_or_default()
        .is_empty()
        && env::var("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
            .unwrap_or_default()
            .is_empty()
    {
        return Ok(None);
    }
    let exporter = opentelemetry_otlp::SpanExporter::builder()
        .with_tonic()
        .build()?;
    let provider = SdkTracerProvider::builder()
        .with_batch_exporter(exporter)
        .with_resource(
            Resource::builder()
                .with_service_name("permitsignal-quality")
                .build(),
        )
        .build();
    tracing_subscriber::registry()
        .with(
            tracing_subscriber::filter::Targets::new()
                .with_default(tracing_subscriber::filter::LevelFilter::OFF)
                .with_target("quality_engine_server", tracing::Level::INFO),
        )
        .with(tracing_opentelemetry::layer().with_tracer(provider.tracer("permitsignal-quality")))
        .try_init()?;
    Ok(Some(provider))
}

struct Headers<'a>(&'a HeaderMap);
impl Extractor for Headers<'_> {
    fn get(&self, key: &str) -> Option<&str> {
        self.0.get(key)?.to_str().ok()
    }
    fn keys(&self) -> Vec<&str> {
        self.0.keys().map(|key| key.as_str()).collect()
    }
}

fn duration() -> &'static HistogramVec {
    static METRIC: OnceLock<HistogramVec> = OnceLock::new();
    METRIC.get_or_init(|| {
        let metric = HistogramVec::new(
            HistogramOpts::new(
                "permitsignal_http_request_seconds",
                "HTTP request duration.",
            )
            .buckets(prometheus::DEFAULT_BUCKETS.to_vec()),
            &["method", "route", "status"],
        )
        .expect("valid HTTP metric");
        prometheus::default_registry()
            .register(Box::new(metric.clone()))
            .expect("register HTTP metric");
        metric
    })
}

pub async fn middleware(request: Request, next: Next) -> Response {
    let route = request
        .extensions()
        .get::<MatchedPath>()
        .map(MatchedPath::as_str)
        .unwrap_or("unmatched")
        .to_owned();
    let method = request.method().to_string();
    let parent = global::get_text_map_propagator(|propagator| {
        propagator.extract(&Headers(request.headers()))
    });
    let span = tracing::info_span!("http.request", otel.name = %format!("{method} {route}"),
        http.request.method = %method, http.route = %route, http.response.status_code = tracing::field::Empty);
    let _ = span.set_parent(parent);
    let start = Instant::now();
    let response = next.run(request).instrument(span.clone()).await;
    let status = response.status().as_u16();
    span.record("http.response.status_code", i64::from(status));
    if route != "/metrics" {
        duration()
            .with_label_values(&[&method, &route, &status.to_string()])
            .observe(start.elapsed().as_secs_f64());
    }
    response
}

pub async fn metrics() -> impl IntoResponse {
    // Register the histogram even before the first request.
    let _ = duration();
    let encoder = TextEncoder::new();
    let mut buffer = Vec::new();
    encoder
        .encode(&prometheus::gather(), &mut buffer)
        .expect("encode metrics");
    (
        [(
            axum::http::header::CONTENT_TYPE,
            encoder.format_type().to_owned(),
        )],
        buffer,
    )
}
