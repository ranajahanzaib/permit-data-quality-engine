use chrono::{DateTime, FixedOffset, NaiveDate};
use permit_contract::{CanonicalPermit, FieldLineage, NormalizeRequest, Operator};
use serde_json::{Map, Value};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, BTreeSet};
use thiserror::Error;

const ALLOWED_TARGETS: &[&str] = &[
    "permit_number",
    "parent_permit_number",
    "original_permit_type",
    "permit_category",
    "original_status",
    "standardized_status",
    "work_description",
    "building_use",
    "construction_activity",
    "application_date",
    "issuance_date",
    "expiration_date",
    "completion_date",
    "source_modified_at",
    "original_address",
    "normalized_address",
    "street_number",
    "street_name",
    "unit",
    "municipality",
    "administrative_region",
    "postal_code",
    "country",
    "parcel_identifier",
    "latitude",
    "longitude",
    "declared_valuation",
    "currency",
    "permit_fee",
    "valuation_type",
];

#[derive(Debug, Error, PartialEq)]
pub enum NormalizeError {
    #[error("mapping target is not part of canonical contract: {0}")]
    UnknownTarget(String),
    #[error("mapping source field appears more than once: {0}")]
    DuplicateTarget(String),
    #[error("source identity is empty")]
    MissingIdentity,
}

pub fn normalize(req: NormalizeRequest) -> Result<CanonicalPermit, NormalizeError> {
    if req.source_id.trim().is_empty() || req.source_record_id.trim().is_empty() {
        return Err(NormalizeError::MissingIdentity);
    }
    let mut fields = BTreeMap::new();
    let mut lineage = BTreeMap::new();
    let mut mapped = BTreeSet::new();
    for mapping in &req.mapping.fields {
        if !ALLOWED_TARGETS.contains(&mapping.target.as_str()) {
            return Err(NormalizeError::UnknownTarget(mapping.target.clone()));
        }
        if !mapped.insert(mapping.target.as_str()) {
            return Err(NormalizeError::DuplicateTarget(mapping.target.clone()));
        }
        let original = req
            .raw_record
            .get(&mapping.source)
            .cloned()
            .unwrap_or(Value::Null);
        let transformed = transform(&original, &mapping.operator);
        fields.insert(mapping.target.clone(), transformed);
        lineage.insert(
            mapping.target.clone(),
            FieldLineage {
                source_field: mapping.source.clone(),
                original_value: original,
                transformation_id: format!("{:?}", mapping.operator).to_ascii_lowercase(),
                mapping_version: req.mapping.version.clone(),
            },
        );
    }
    let unmapped_fields = req
        .raw_record
        .iter()
        .filter(|(key, _)| !req.mapping.fields.iter().any(|m| &m.source == *key))
        .map(|(k, v)| (k.clone(), v.clone()))
        .collect::<BTreeMap<_, _>>();
    let permit_number = fields.get("permit_number").and_then(value_to_string);
    let mut record = CanonicalPermit {
        contract_version: permit_contract::CONTRACT_VERSION.to_string(),
        source_id: req.source_id,
        municipality_id: req.municipality_id,
        source_record_id: req.source_record_id,
        permit_number,
        fields,
        unmapped_fields,
        field_lineage: lineage,
        content_fingerprint: String::new(),
        mapping_version: req.mapping.version,
    };
    record.content_fingerprint = fingerprint(&record);
    Ok(record)
}

fn transform(value: &Value, op: &Operator) -> Value {
    if matches!(op, Operator::CurrencyUsd) {
        return Value::String("USD".into());
    }
    if matches!(op, Operator::CurrencyCad) {
        return Value::String("CAD".into());
    }
    let Some(text) = value_to_string(value) else {
        return value.clone();
    };
    match op {
        Operator::Copy => value.clone(),
        Operator::Trim => Value::String(text.trim().to_string()),
        Operator::NormalizeWhitespace => {
            Value::String(text.split_whitespace().collect::<Vec<_>>().join(" "))
        }
        Operator::Uppercase => Value::String(text.trim().to_uppercase()),
        Operator::DateOnly => {
            Value::String(parse_date(&text).unwrap_or_else(|| text.trim().to_string()))
        }
        Operator::DecimalString => {
            Value::String(normalize_decimal(&text).unwrap_or_else(|| text.trim().to_string()))
        }
        Operator::CurrencyUsd | Operator::CurrencyCad => unreachable!("handled above"),
    }
}

fn value_to_string(value: &Value) -> Option<String> {
    match value {
        Value::String(v) => Some(v.clone()),
        Value::Number(v) => Some(v.to_string()),
        _ => None,
    }
}

fn parse_date(value: &str) -> Option<String> {
    let trimmed = value.trim();
    if let Ok(date) = NaiveDate::parse_from_str(trimmed, "%Y-%m-%d") {
        return Some(date.format("%Y-%m-%d").to_string());
    }
    for format in ["%m/%d/%Y", "%Y/%m/%d", "%d-%b-%Y"] {
        if let Ok(date) = NaiveDate::parse_from_str(trimmed, format) {
            return Some(date.format("%Y-%m-%d").to_string());
        }
    }
    if let Ok(ts) = DateTime::<FixedOffset>::parse_from_rfc3339(trimmed) {
        return Some(ts.date_naive().format("%Y-%m-%d").to_string());
    }
    None
}

fn normalize_decimal(value: &str) -> Option<String> {
    let cleaned = value.trim().replace(['$', ',', ' '], "");
    if cleaned.is_empty() {
        return None;
    }
    let negative_parens = cleaned.starts_with('(') && cleaned.ends_with(')');
    let mut number = if negative_parens {
        cleaned[1..cleaned.len() - 1].to_string()
    } else {
        cleaned
    };
    let explicitly_negative = number.starts_with('-');
    if explicitly_negative {
        number.remove(0);
    }
    if number.is_empty()
        || number.matches('.').count() > 1
        || !number.chars().all(|c| c.is_ascii_digit() || c == '.')
    {
        return None;
    }
    let mut parts = number.split('.');
    let whole = parts.next()?;
    let fraction = parts.next().unwrap_or("");
    if whole.is_empty() && fraction.is_empty() {
        return None;
    }
    let whole = whole.trim_start_matches('0');
    let whole = if whole.is_empty() { "0" } else { whole };
    let fraction = fraction.trim_end_matches('0');
    let sign = if negative_parens || explicitly_negative {
        "-"
    } else {
        ""
    };
    if fraction.is_empty() {
        Some(format!("{sign}{whole}"))
    } else {
        Some(format!("{sign}{whole}.{fraction}"))
    }
}

fn fingerprint(record: &CanonicalPermit) -> String {
    let mut stable = Map::new();
    stable.insert("source_id".into(), Value::String(record.source_id.clone()));
    stable.insert(
        "source_record_id".into(),
        Value::String(record.source_record_id.clone()),
    );
    // Fingerprint source values, not only currently mapped values, so a source-side
    // change to an unmapped field is still detectable and can trigger review.
    let mut originals = BTreeMap::new();
    for lineage in record.field_lineage.values() {
        originals.insert(lineage.source_field.clone(), lineage.original_value.clone());
    }
    originals.extend(record.unmapped_fields.clone());
    stable.insert(
        "source_fields".into(),
        serde_json::to_value(originals).unwrap_or(Value::Null),
    );
    let bytes = serde_json::to_vec(&stable).unwrap_or_default();
    format!("sha256:{}", hex(&Sha256::digest(bytes)))
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|b| format!("{b:02x}")).collect()
}

#[cfg(test)]
mod tests {
    use super::*;
    use permit_contract::{FieldMapping, MappingConfig};
    #[test]
    fn normalize_is_deterministic_and_keeps_unmapped_provenance() {
        let mut raw = Map::new();
        raw.insert("permit".into(), Value::String(" P-1 ".into()));
        raw.insert("date".into(), Value::String("01/02/2024".into()));
        raw.insert("extra".into(), Value::String("kept".into()));
        let req = NormalizeRequest {
            source_id: "s".into(),
            municipality_id: "city".into(),
            source_record_id: "1".into(),
            raw_record: raw,
            mapping: MappingConfig {
                version: "m1".into(),
                fields: vec![
                    FieldMapping {
                        source: "permit".into(),
                        target: "permit_number".into(),
                        operator: Operator::Trim,
                    },
                    FieldMapping {
                        source: "date".into(),
                        target: "application_date".into(),
                        operator: Operator::DateOnly,
                    },
                ],
            },
        };
        let record = normalize(req.clone()).unwrap();
        assert_eq!(record.fields["permit_number"], "P-1");
        assert_eq!(record.fields["application_date"], "2024-01-02");
        assert_eq!(record.unmapped_fields["extra"], "kept");
        assert_eq!(
            record.field_lineage["permit_number"].original_value,
            " P-1 "
        );
        assert_eq!(
            record.content_fingerprint,
            normalize(req.clone()).unwrap().content_fingerprint
        );
        let mut changed = req;
        changed
            .raw_record
            .insert("extra".into(), Value::String("changed".into()));
        assert_ne!(
            record.content_fingerprint,
            normalize(changed).unwrap().content_fingerprint
        );
    }
    #[test]
    fn decimal_strings_keep_exact_decimal_text_without_float_json_coercion() {
        assert_eq!(normalize_decimal("$1,234.50").as_deref(), Some("1234.5"));
        assert_eq!(normalize_decimal("(20.25)").as_deref(), Some("-20.25"));
        assert_eq!(
            normalize_decimal("12345678901234567890.12345678901234567890").as_deref(),
            Some("12345678901234567890.1234567890123456789")
        );
        assert_eq!(normalize_decimal("not money"), None);
    }
    #[test]
    fn unsafe_mapping_targets_are_rejected() {
        let req = NormalizeRequest {
            source_id: "s".into(),
            municipality_id: "city".into(),
            source_record_id: "1".into(),
            raw_record: Map::new(),
            mapping: MappingConfig {
                version: "m1".into(),
                fields: vec![FieldMapping {
                    source: "x".into(),
                    target: "drop_table".into(),
                    operator: Operator::Copy,
                }],
            },
        };
        assert!(matches!(
            normalize(req),
            Err(NormalizeError::UnknownTarget(_))
        ));
    }
}

#[cfg(test)]
mod properties;
