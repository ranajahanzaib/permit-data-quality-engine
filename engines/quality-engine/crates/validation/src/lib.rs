use permit_contract::{CanonicalPermit, ResolutionStatus, Severity, ValidationPolicy, Violation};
use serde_json::Value;

pub fn validate(record: &CanonicalPermit, rule_version: &str) -> Vec<Violation> {
    let mut out = Vec::new();
    let mut add =
        |id: &str, severity: Severity, field: Option<&str>, expected: &str, explanation: &str| {
            let observed_value = field.and_then(|f| record.fields.get(f).cloned());
            out.push(Violation {
                rule_id: id.into(),
                rule_version: rule_version.into(),
                severity,
                field: field.map(str::to_owned),
                observed_value,
                expected: expected.into(),
                explanation: explanation.into(),
                resolution_status: ResolutionStatus::Open,
            });
        };
    if record.source_id.trim().is_empty() || record.source_record_id.trim().is_empty() {
        add(
            "identity.source_missing",
            Severity::Critical,
            None,
            "source and record IDs present",
            "Source identity is required for traceability.",
        );
    }
    for field in ["application_date", "issuance_date", "completion_date"] {
        if let Some(value) = record.fields.get(field).filter(|v| !v.is_null()) {
            let valid = value
                .as_str()
                .is_some_and(|s| chrono::NaiveDate::parse_from_str(s, "%Y-%m-%d").is_ok());
            if !valid {
                add(
                    "date.format",
                    Severity::Error,
                    Some(field),
                    "ISO date YYYY-MM-DD",
                    "Date value could not be validated as an ISO date.",
                );
            }
        }
    }
    let app = date_field(record, "application_date");
    let issued = date_field(record, "issuance_date");
    let complete = date_field(record, "completion_date");
    if let (Some(a), Some(i)) = (app, issued) {
        if i < a {
            add(
                "date.issue_before_application",
                Severity::Error,
                Some("issuance_date"),
                "issuance date on or after application date",
                "Issuance date precedes application date.",
            );
        }
    }
    if let (Some(i), Some(c)) = (issued, complete) {
        if c < i {
            add(
                "date.completion_before_issuance",
                Severity::Warning,
                Some("completion_date"),
                "completion date on or after issuance date",
                "Completion date precedes issuance date; source-specific lifecycle exceptions may apply.",
            );
        }
    }
    if record
        .fields
        .get("permit_number")
        .is_none_or(Value::is_null)
    {
        add(
            "identity.permit_number_missing",
            Severity::Warning,
            Some("permit_number"),
            "permit number present where source requires it",
            "No permit number was mapped.",
        );
    }
    if record
        .fields
        .get("permit_category")
        .is_none_or(Value::is_null)
    {
        add(
            "taxonomy.unclassified",
            Severity::Warning,
            Some("permit_category"),
            "mapped taxonomy category",
            "Permit category is missing or unclassified.",
        );
    }
    if let Some(value) = record
        .fields
        .get("declared_valuation")
        .and_then(Value::as_str)
    {
        if !valid_decimal(value) {
            add(
                "finance.valuation_format",
                Severity::Error,
                Some("declared_valuation"),
                "exact decimal text with optional leading minus sign",
                "Declared valuation is not a valid decimal representation.",
            );
        }
        if value.starts_with('-') {
            add(
                "finance.negative_valuation",
                Severity::Error,
                Some("declared_valuation"),
                "non-negative exact decimal",
                "Declared valuation is negative.",
            );
        }
        if !record
            .fields
            .get("currency")
            .and_then(Value::as_str)
            .is_some_and(|s| matches!(s, "USD" | "CAD"))
        {
            add(
                "finance.currency_unknown",
                Severity::Warning,
                Some("currency"),
                "known source currency (USD or CAD)",
                "A valuation is present but its currency is not recognized.",
            );
        }
    }
    let lat = decimal_field(record, "latitude");
    let lon = decimal_field(record, "longitude");
    if let Some(v) = lat {
        if !(-90.0..=90.0).contains(&v) {
            add(
                "geo.latitude_range",
                Severity::Error,
                Some("latitude"),
                "latitude between -90 and 90",
                "Latitude falls outside the valid range.",
            );
        }
    }
    if let Some(v) = lon {
        if !(-180.0..=180.0).contains(&v) {
            add(
                "geo.longitude_range",
                Severity::Error,
                Some("longitude"),
                "longitude between -180 and 180",
                "Longitude falls outside the valid range.",
            );
        }
    }
    if lat.is_some() != lon.is_some() {
        add(
            "geo.coordinate_pair",
            Severity::Warning,
            None,
            "latitude and longitude both present or both null",
            "Only one coordinate component is available.",
        );
    }
    out
}
fn valid_decimal(value: &str) -> bool {
    let digits = value.strip_prefix('-').unwrap_or(value);
    let mut parts = digits.split('.');
    let whole = parts.next().unwrap_or_default();
    let fraction = parts.next();
    !whole.is_empty()
        && whole.chars().all(|c| c.is_ascii_digit())
        && fraction.is_none_or(|f| !f.is_empty() && f.chars().all(|c| c.is_ascii_digit()))
        && parts.next().is_none()
}

pub fn validate_with_policy(record: &CanonicalPermit, policy: &ValidationPolicy) -> Vec<Violation> {
    let mut violations = validate(record, &policy.version);
    for rule in &policy.overrides {
        if !rule.enabled {
            violations.retain(|violation| violation.rule_id != rule.rule_id);
        } else if let Some(severity) = &rule.severity {
            for violation in violations.iter_mut().filter(|v| v.rule_id == rule.rule_id) {
                violation.severity = severity.clone();
            }
        }
    }
    violations
}
fn date_field(r: &CanonicalPermit, f: &str) -> Option<chrono::NaiveDate> {
    r.fields
        .get(f)?
        .as_str()
        .and_then(|s| chrono::NaiveDate::parse_from_str(s, "%Y-%m-%d").ok())
}
fn decimal_field(r: &CanonicalPermit, f: &str) -> Option<f64> {
    let value = r.fields.get(f)?;
    value.as_f64().or_else(|| value.as_str()?.parse().ok())
}

#[cfg(test)]
mod tests {
    use super::*;
    use permit_contract::FieldLineage;
    use std::collections::BTreeMap;
    fn record(fields: BTreeMap<String, Value>) -> CanonicalPermit {
        CanonicalPermit {
            contract_version: "1.0.0".into(),
            source_id: "s".into(),
            municipality_id: "c".into(),
            source_record_id: "r".into(),
            permit_number: None,
            fields,
            unmapped_fields: BTreeMap::new(),
            field_lineage: BTreeMap::<String, FieldLineage>::new(),
            content_fingerprint: "f".into(),
            mapping_version: "m1".into(),
        }
    }
    #[test]
    fn temporal_and_coordinate_violations_are_explainable() {
        let mut f = BTreeMap::new();
        f.insert(
            "application_date".into(),
            Value::String("2024-04-01".into()),
        );
        f.insert("issuance_date".into(), Value::String("2024-03-01".into()));
        f.insert("latitude".into(), Value::String("120".into()));
        let v = validate(&record(f), "rules-1");
        assert!(
            v.iter()
                .any(|x| x.rule_id == "date.issue_before_application"
                    && x.field.as_deref() == Some("issuance_date"))
        );
        assert!(v.iter().any(|x| x.rule_id == "geo.latitude_range"));
    }
    #[test]
    fn missing_permit_number_is_warning_not_silent() {
        let v = validate(&record(BTreeMap::new()), "r1");
        assert!(
            v.iter()
                .any(|x| x.rule_id == "identity.permit_number_missing"
                    && x.severity == Severity::Warning)
        );
    }
    #[test]
    fn policy_can_disable_or_adjust_a_rule_without_custom_code() {
        let policy = ValidationPolicy {
            version: "rules-2".into(),
            overrides: vec![permit_contract::RuleOverride {
                rule_id: "identity.permit_number_missing".into(),
                enabled: true,
                severity: Some(Severity::Info),
            }],
        };
        let v = validate_with_policy(&record(BTreeMap::new()), &policy);
        let missing = v
            .iter()
            .find(|item| item.rule_id == "identity.permit_number_missing")
            .unwrap();
        assert_eq!(missing.rule_version, "rules-2");
        assert_eq!(missing.severity, Severity::Info);
    }
}

#[cfg(test)]
mod properties;
