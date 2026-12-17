mod telemetry;

use axum::{
    Json, Router,
    extract::DefaultBodyLimit,
    extract::Path,
    http::StatusCode,
    routing::{get, post},
};
use permit_contract::{
    CanonicalPermit, ConfidenceBreakdown, ConfidenceProfile, MappingConfig, NormalizeRequest,
    ProcessResponse, ValidationPolicy, Violation,
};
use permit_schema_drift::{FieldSpec, SchemaDiff, diff};
use serde::Deserialize;
use std::{
    env, fs,
    path::{Component, Path as FsPath, PathBuf},
};
use tokio::net::TcpListener;

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let telemetry = telemetry::init()?;
    let bind = env::var("QUALITY_ENGINE_BIND").unwrap_or_else(|_| "127.0.0.1:8082".into());
    let listener = TcpListener::bind(&bind).await?;
    println!("quality-engine listening on {bind}");
    axum::serve(listener, app())
        .with_graceful_shutdown(shutdown_signal())
        .await?;
    if let Some(provider) = telemetry {
        let _ = provider.shutdown();
    }
    Ok(())
}

async fn shutdown_signal() {
    #[cfg(unix)]
    {
        let mut terminate =
            tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
                .expect("install termination handler");
        tokio::select! {
            _ = tokio::signal::ctrl_c() => {},
            _ = terminate.recv() => {},
        }
    }
    #[cfg(not(unix))]
    let _ = tokio::signal::ctrl_c().await;
}

fn app() -> Router {
    Router::new()
        .route("/healthz", get(|| async { "ok" }))
        .route("/metrics", get(telemetry::metrics))
        .route("/v1/process", post(process))
        .route("/v1/score", post(score))
        .route("/v1/profiles/validate", post(validate_profile))
        .route("/v1/mappings/{source_id}", get(mapping))
        .route("/v1/schema/diff", post(schema_diff))
        .route("/v1/duplicates/compare", post(compare_duplicates))
        .route("/v1/duplicates/compare-batch", post(compare_batch))
        .layer(DefaultBodyLimit::max(2_000_000))
        .layer(axum::middleware::from_fn(telemetry::middleware))
}

#[derive(Deserialize)]
struct ScoreInput {
    record: CanonicalPermit,
    violations: Vec<Violation>,
    profile: ConfidenceProfile,
}

async fn score(
    Json(input): Json<ScoreInput>,
) -> Result<Json<ConfidenceBreakdown>, (StatusCode, String)> {
    permit_confidence::score_with_profile(&input.record, &input.violations, &input.profile)
        .map(Json)
        .map_err(|e| (StatusCode::UNPROCESSABLE_ENTITY, e.to_string()))
}

async fn validate_profile(
    Json(profile): Json<ConfidenceProfile>,
) -> Result<StatusCode, (StatusCode, String)> {
    permit_confidence::validate_profile(&profile)
        .map(|_| StatusCode::NO_CONTENT)
        .map_err(|e| (StatusCode::UNPROCESSABLE_ENTITY, e.to_string()))
}

#[derive(Deserialize)]
struct ProcessInput {
    source_id: String,
    municipality_id: String,
    source_record_id: String,
    raw_record: serde_json::Map<String, serde_json::Value>,
    #[serde(default)]
    mapping: Option<MappingConfig>,
    #[serde(default)]
    ruleset_version: Option<String>,
    #[serde(default)]
    validation_policy: Option<ValidationPolicy>,
    #[serde(default)]
    confidence_profile: Option<ConfidenceProfile>,
}
async fn process(
    Json(input): Json<ProcessInput>,
) -> Result<Json<ProcessResponse>, (StatusCode, String)> {
    let mapping = input
        .mapping
        .or_else(|| configured_mapping(&input.source_id))
        .ok_or((
            StatusCode::UNPROCESSABLE_ENTITY,
            "unknown source or missing mapping".into(),
        ))?;
    let request = NormalizeRequest {
        source_id: input.source_id,
        municipality_id: input.municipality_id,
        source_record_id: input.source_record_id,
        raw_record: input.raw_record,
        mapping,
    };
    let record = tracing::info_span!("permit.normalize")
        .in_scope(|| permit_normalization::normalize(request))
        .map_err(|e| (StatusCode::UNPROCESSABLE_ENTITY, e.to_string()))?;
    let policy = input.validation_policy.unwrap_or_else(|| ValidationPolicy {
        version: input.ruleset_version.unwrap_or_else(default_rules_version),
        overrides: vec![],
    });
    let violations = tracing::info_span!("permit.validate")
        .in_scope(|| permit_validation::validate_with_policy(&record, &policy));
    let profile = input
        .confidence_profile
        .unwrap_or_else(default_confidence_profile);
    let confidence = tracing::info_span!("permit.score")
        .in_scope(|| permit_confidence::score_with_profile(&record, &violations, &profile))
        .map_err(|e| (StatusCode::UNPROCESSABLE_ENTITY, e.to_string()))?;
    Ok(Json(ProcessResponse {
        record,
        violations,
        confidence,
    }))
}

async fn mapping(Path(source_id): Path<String>) -> Result<Json<MappingConfig>, StatusCode> {
    configured_mapping(&source_id)
        .map(Json)
        .ok_or(StatusCode::NOT_FOUND)
}

fn configured_mapping(source_id: &str) -> Option<MappingConfig> {
    #[derive(Deserialize)]
    struct Registry {
        sources: Vec<Source>,
    }
    #[derive(Deserialize)]
    struct Source {
        id: String,
        #[serde(rename = "mappingConfig")]
        mapping_config: String,
    }
    #[derive(Deserialize)]
    struct MappingFile {
        #[serde(rename = "sourceId")]
        source_id: String,
        #[serde(flatten)]
        mapping: MappingConfig,
    }

    let root = project_root()?;
    let registry: Registry =
        serde_json::from_str(&fs::read_to_string(root.join("configs/sources/registry.json")).ok()?)
            .ok()?;
    let source = registry.sources.into_iter().find(|s| s.id == source_id)?;
    let relative = FsPath::new(&source.mapping_config);
    if !relative.starts_with("configs/mappings")
        || relative
            .components()
            .any(|c| !matches!(c, Component::Normal(_)))
    {
        return None;
    }
    let mapping_dir = root.join("configs/mappings").canonicalize().ok()?;
    let file = root.join(relative).canonicalize().ok()?;
    if !file.starts_with(mapping_dir) {
        return None;
    }
    let parsed: MappingFile = serde_json::from_str(&fs::read_to_string(file).ok()?).ok()?;
    (parsed.source_id == source_id).then_some(parsed.mapping)
}

fn project_root() -> Option<PathBuf> {
    if let Ok(root) = env::var("PERMITSIGNAL_ROOT") {
        let path = PathBuf::from(root).canonicalize().ok()?;
        return path
            .join("configs/sources/registry.json")
            .is_file()
            .then_some(path);
    }
    env::current_dir()
        .ok()?
        .ancestors()
        .find(|p| p.join("configs/sources/registry.json").is_file())
        .map(PathBuf::from)
}

fn default_rules_version() -> String {
    #[derive(Deserialize)]
    struct File {
        version: String,
    }
    project_root()
        .and_then(|root| {
            fs::read_to_string(root.join("configs/quality-rules/default.v1.json")).ok()
        })
        .and_then(|document| serde_json::from_str::<File>(&document).ok())
        .map(|v| v.version)
        .unwrap_or_else(|| "rules-1.0.0".into())
}
fn default_confidence_profile() -> ConfidenceProfile {
    project_root()
        .and_then(|root| {
            fs::read_to_string(root.join("configs/confidence-profiles/default.v1.json")).ok()
        })
        .and_then(|document| serde_json::from_str(&document).ok())
        .unwrap_or_else(permit_confidence::default_profile)
}

#[derive(Deserialize)]
struct DiffInput {
    old: Vec<FieldSpec>,
    new: Vec<FieldSpec>,
}
async fn schema_diff(Json(input): Json<DiffInput>) -> Json<SchemaDiff> {
    Json(diff(&input.old, &input.new))
}
#[derive(Deserialize)]
struct DuplicateInput {
    left: CanonicalPermit,
    right: CanonicalPermit,
}
async fn compare_duplicates(
    Json(input): Json<DuplicateInput>,
) -> Json<permit_entity_resolution::MatchEvidence> {
    Json(permit_entity_resolution::compare(&input.left, &input.right))
}

async fn compare_batch(
    Json(input): Json<Vec<DuplicateInput>>,
) -> Result<Json<Vec<permit_entity_resolution::MatchEvidence>>, StatusCode> {
    if input.len() > 200 {
        return Err(StatusCode::PAYLOAD_TOO_LARGE);
    }
    Ok(Json(
        input
            .iter()
            .map(|pair| permit_entity_resolution::compare(&pair.left, &pair.right))
            .collect(),
    ))
}

#[cfg(test)]
mod tests {
    use super::*;
    use axum::{
        body::{Body, to_bytes},
        http::{Request, header},
    };
    use serde_json::{Value, json};
    use tower::ServiceExt;

    async fn post(uri: &str, value: Value) -> axum::response::Response {
        app()
            .oneshot(
                Request::builder()
                    .method("POST")
                    .uri(uri)
                    .header(header::CONTENT_TYPE, "application/json")
                    .body(Body::from(value.to_string()))
                    .unwrap(),
            )
            .await
            .unwrap()
    }

    #[tokio::test]
    async fn metrics_use_route_templates() {
        let _ = app()
            .oneshot(
                Request::builder()
                    .uri("/v1/mappings/private-id")
                    .body(Body::empty())
                    .unwrap(),
            )
            .await
            .unwrap();
        let response = app()
            .oneshot(
                Request::builder()
                    .uri("/metrics")
                    .body(Body::empty())
                    .unwrap(),
            )
            .await
            .unwrap();
        let bytes = to_bytes(response.into_body(), 1_000_000).await.unwrap();
        let body = std::str::from_utf8(&bytes).unwrap();
        assert!(body.contains("/v1/mappings/{source_id}"));
        assert!(!body.contains("private-id"));
    }

    #[tokio::test]
    async fn process_endpoint_normalizes_preserves_unknowns_and_scores() {
        let response=post("/v1/process",json!({
            "source_id":"chicago-building-permits","municipality_id":"chicago","source_record_id":"row-1",
            "raw_record":{"permit_":" P-42 ","issue_date":"2024-01-05","reported_cost":"$1,250.50","unmapped":"keep"},
            "mapping":{"version":"m1","fields":[
                {"source":"permit_","target":"permit_number","operator":"trim"},
                {"source":"issue_date","target":"issuance_date","operator":"date_only"},
                {"source":"reported_cost","target":"declared_valuation","operator":"decimal_string"}
            ]}
        })).await;
        assert_eq!(response.status(), StatusCode::OK);
        let body = to_bytes(response.into_body(), 2_000_000).await.unwrap();
        let value: Value = serde_json::from_slice(&body).unwrap();
        assert_eq!(value["record"]["fields"]["permit_number"], "P-42");
        assert_eq!(value["record"]["fields"]["declared_valuation"], "1250.5");
        assert_eq!(value["record"]["unmapped_fields"]["unmapped"], "keep");
        assert_eq!(value["confidence"]["freshness"], Value::Null);
    }

    #[tokio::test]
    async fn configured_source_mapping_is_loaded_when_request_omits_one() {
        let response = post(
            "/v1/process",
            json!({
                "source_id":"chicago-building-permits","municipality_id":"chicago","source_record_id":"row-2",
                "raw_record":{"permit_":"10002","permit_type":"PERMIT - ELECTRIC","permit_status":"ACTIVE","issue_date":"2024-01-05","application_start_date":"2024-01-01","street_number":"1","street_name":"Main Street","latitude":"41.88","longitude":"-87.63","reported_cost":"12345678901234567890.1234567890123456789"}
            }),
        )
        .await;
        assert_eq!(response.status(), StatusCode::OK);
        let bytes = to_bytes(response.into_body(), 2_000_000).await.unwrap();
        let value: Value = serde_json::from_slice(&bytes).unwrap();
        assert_eq!(value["record"]["fields"]["currency"], "USD");
        assert_eq!(
            value["record"]["fields"]["declared_valuation"],
            "12345678901234567890.1234567890123456789"
        );
    }

    #[test]
    fn every_registry_mapping_parses_and_uses_only_canonical_targets() {
        #[derive(Deserialize)]
        struct Registry {
            sources: Vec<Source>,
        }
        #[derive(Deserialize)]
        struct Source {
            id: String,
        }
        let root = project_root().unwrap();
        let registry: Registry = serde_json::from_str(
            &fs::read_to_string(root.join("configs/sources/registry.json")).unwrap(),
        )
        .unwrap();
        for source in registry.sources {
            let mapping = configured_mapping(&source.id)
                .unwrap_or_else(|| panic!("missing mapping for {}", source.id));
            let normalized = permit_normalization::normalize(NormalizeRequest {
                source_id: source.id.clone(),
                municipality_id: "test".into(),
                source_record_id: "test-row".into(),
                raw_record: serde_json::Map::new(),
                mapping,
            })
            .unwrap_or_else(|error| panic!("invalid mapping for {}: {error}", source.id));
            assert_eq!(normalized.source_id, source.id);
        }
    }

    #[tokio::test]
    async fn invalid_mapping_is_rejected_and_schema_changes_are_classified() {
        let invalid=post("/v1/process",json!({"source_id":"s","municipality_id":"c","source_record_id":"1","raw_record":{},"mapping":{"version":"m1","fields":[{"source":"x","target":"arbitrary","operator":"copy"}]}})).await;
        assert_eq!(invalid.status(), StatusCode::UNPROCESSABLE_ENTITY);
        let diff=post("/v1/schema/diff",json!({"old":[{"name":"id","data_type":"string","nullable":false,"required":true}],"new":[]})).await;
        assert_eq!(diff.status(), StatusCode::OK);
        let bytes = to_bytes(diff.into_body(), 2_000_000).await.unwrap();
        let value: Value = serde_json::from_slice(&bytes).unwrap();
        assert_eq!(value["classification"], "breaking");
    }

    #[tokio::test]
    async fn profile_validation_and_rescoring_preserve_methodology() {
        let profile = json!({
            "version":"test-v2",
            "weights":{"provenance":0.4,"completeness":0.3,"validation":0.3,"freshness":0.0},
            "required_completeness_fields":["permit_number"]
        });
        assert_eq!(
            post("/v1/profiles/validate", profile.clone())
                .await
                .status(),
            StatusCode::NO_CONTENT
        );
        let processed = post(
            "/v1/process",
            json!({
                "source_id":"chicago-building-permits","municipality_id":"chicago",
                "source_record_id":"test","raw_record":{"permit_":"P-1"}
            }),
        )
        .await;
        let bytes = to_bytes(processed.into_body(), 2_000_000).await.unwrap();
        let result: Value = serde_json::from_slice(&bytes).unwrap();
        let response = post(
            "/v1/score",
            json!({
                "record":result["record"],"violations":result["violations"],"profile":profile
            }),
        )
        .await;
        assert_eq!(response.status(), StatusCode::OK);
        let bytes = to_bytes(response.into_body(), 2_000_000).await.unwrap();
        let score: Value = serde_json::from_slice(&bytes).unwrap();
        assert_eq!(score["methodology_version"], "test-v2");
        assert_eq!(score["score"], 100.0);
        assert_eq!(score["weights"]["provenance"], 0.4);
        let invalid = json!({
            "version":"bad","weights":{"provenance":0.4,"completeness":0.3,"validation":0.3,"freshness":0.0},
            "required_completeness_fields":["permit_number","permit_number"]
        });
        assert_eq!(
            post("/v1/profiles/validate", invalid).await.status(),
            StatusCode::UNPROCESSABLE_ENTITY
        );
    }
}
