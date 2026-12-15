use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use std::collections::BTreeMap;

pub const CONTRACT_VERSION: &str = "1.0.0";

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct FieldLineage {
    pub source_field: String,
    pub original_value: Value,
    pub transformation_id: String,
    pub mapping_version: String,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct CanonicalPermit {
    pub contract_version: String,
    pub source_id: String,
    pub municipality_id: String,
    pub source_record_id: String,
    pub permit_number: Option<String>,
    pub fields: BTreeMap<String, Value>,
    pub unmapped_fields: BTreeMap<String, Value>,
    pub field_lineage: BTreeMap<String, FieldLineage>,
    pub content_fingerprint: String,
    pub mapping_version: String,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct NormalizeRequest {
    pub source_id: String,
    pub municipality_id: String,
    pub source_record_id: String,
    pub raw_record: Map<String, Value>,
    pub mapping: MappingConfig,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct MappingConfig {
    pub version: String,
    pub fields: Vec<FieldMapping>,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct FieldMapping {
    pub source: String,
    pub target: String,
    pub operator: Operator,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "snake_case")]
pub enum Operator {
    Copy,
    Trim,
    NormalizeWhitespace,
    Uppercase,
    DateOnly,
    DecimalString,
    CurrencyUsd,
    CurrencyCad,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct Violation {
    pub rule_id: String,
    pub rule_version: String,
    pub severity: Severity,
    pub field: Option<String>,
    pub observed_value: Option<Value>,
    pub expected: String,
    pub explanation: String,
    pub resolution_status: ResolutionStatus,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "lowercase")]
pub enum Severity {
    Info,
    Warning,
    Error,
    Critical,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "snake_case")]
pub enum ResolutionStatus {
    Open,
    Resolved,
    Waived,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct ConfidenceBreakdown {
    pub provenance: f64,
    pub completeness: f64,
    pub validation: f64,
    pub freshness: Option<f64>,
    pub score: f64,
    pub methodology_version: String,
    #[serde(default)]
    pub weights: BTreeMap<String, f64>,
    #[serde(default)]
    pub required_completeness_fields: Vec<String>,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct ConfidenceProfile {
    pub version: String,
    pub weights: BTreeMap<String, f64>,
    pub required_completeness_fields: Vec<String>,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct RuleOverride {
    pub rule_id: String,
    pub enabled: bool,
    pub severity: Option<Severity>,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct ValidationPolicy {
    pub version: String,
    #[serde(default)]
    pub overrides: Vec<RuleOverride>,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct ProcessResponse {
    pub record: CanonicalPermit,
    pub violations: Vec<Violation>,
    pub confidence: ConfidenceBreakdown,
}
