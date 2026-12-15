use permit_contract::{
    CanonicalPermit, ConfidenceBreakdown, ConfidenceProfile, Severity, Violation,
};
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct ProfileError(pub String);
impl std::fmt::Display for ProfileError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.0)
    }
}
impl std::error::Error for ProfileError {}

pub fn default_profile() -> ConfidenceProfile {
    ConfidenceProfile {
        version: "1.0.0".into(),
        weights: BTreeMap::from([
            ("provenance".into(), 0.30),
            ("completeness".into(), 0.25),
            ("validation".into(), 0.30),
            ("freshness".into(), 0.15),
        ]),
        required_completeness_fields: vec![
            "permit_number".into(),
            "application_date".into(),
            "issuance_date".into(),
            "original_address".into(),
            "permit_category".into(),
        ],
    }
}

pub fn score(record: &CanonicalPermit, violations: &[Violation]) -> ConfidenceBreakdown {
    score_with_profile(record, violations, &default_profile())
        .expect("built-in confidence profile is valid")
}

pub fn score_with_profile(
    record: &CanonicalPermit,
    violations: &[Violation],
    profile: &ConfidenceProfile,
) -> Result<ConfidenceBreakdown, ProfileError> {
    validate_profile(profile)?;
    let provenance = if record.source_id.is_empty() || record.source_record_id.is_empty() {
        0.0
    } else if record.field_lineage.is_empty() {
        50.0
    } else {
        100.0
    };
    let present = profile
        .required_completeness_fields
        .iter()
        .filter(|f| {
            record
                .fields
                .get(*f)
                .is_some_and(|v| !v.is_null() && v.as_str().is_none_or(|s| !s.trim().is_empty()))
        })
        .count();
    let completeness = present as f64 / profile.required_completeness_fields.len() as f64 * 100.0;
    let errors = violations
        .iter()
        .filter(|v| matches!(v.severity, Severity::Error | Severity::Critical))
        .count();
    let validation = (100.0 - errors as f64 * 20.0).max(0.0);
    let observed = [
        ("provenance", provenance),
        ("completeness", completeness),
        ("validation", validation),
    ];
    let denominator: f64 = observed
        .iter()
        .map(|(name, _)| profile.weights[*name])
        .sum();
    let weighted: f64 = observed
        .iter()
        .map(|(name, value)| value * profile.weights[*name])
        .sum();
    Ok(ConfidenceBreakdown {
        provenance,
        completeness,
        validation,
        freshness: None,
        score: (weighted / denominator).round(),
        methodology_version: profile.version.clone(),
        weights: profile.weights.clone(),
        required_completeness_fields: profile.required_completeness_fields.clone(),
    })
}

pub fn validate_profile(profile: &ConfidenceProfile) -> Result<(), ProfileError> {
    let dimensions = ["provenance", "completeness", "validation", "freshness"];
    if profile.version.trim().is_empty() || profile.required_completeness_fields.is_empty() {
        return Err(ProfileError(
            "profile version and completeness fields are required".into(),
        ));
    }
    let unique: std::collections::BTreeSet<_> =
        profile.required_completeness_fields.iter().collect();
    if unique.len() != profile.required_completeness_fields.len()
        || profile
            .required_completeness_fields
            .iter()
            .any(|field| field.trim().is_empty())
    {
        return Err(ProfileError(
            "completeness fields must be nonempty and unique".into(),
        ));
    }
    if profile
        .weights
        .keys()
        .any(|k| !dimensions.contains(&k.as_str()))
        || dimensions.iter().any(|k| !profile.weights.contains_key(*k))
    {
        return Err(ProfileError(
            "profile must define exactly the four supported dimensions".into(),
        ));
    }
    let total: f64 = profile.weights.values().sum();
    if profile.weights.values().any(|w| !w.is_finite() || *w < 0.0)
        || ((total - 1.0).abs() > 0.000001)
    {
        return Err(ProfileError(
            "confidence weights must be finite, non-negative, and sum to 1".into(),
        ));
    }
    let denominator: f64 = ["provenance", "completeness", "validation"]
        .iter()
        .map(|name| profile.weights[*name])
        .sum();
    if denominator <= 0.0 {
        return Err(ProfileError(
            "at least one observed dimension must have positive weight".into(),
        ));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::BTreeMap;
    fn record() -> CanonicalPermit {
        CanonicalPermit {
            contract_version: "1".into(),
            source_id: "s".into(),
            municipality_id: "c".into(),
            source_record_id: "r".into(),
            permit_number: None,
            fields: BTreeMap::new(),
            unmapped_fields: BTreeMap::new(),
            field_lineage: BTreeMap::new(),
            content_fingerprint: "x".into(),
            mapping_version: "m".into(),
        }
    }
    #[test]
    fn freshness_is_not_fabricated_and_weights_renormalize() {
        let s = score(&record(), &[]);
        assert_eq!(s.freshness, None);
        assert_eq!(s.score, 53.0);
    }
    #[test]
    fn methodology_weights_are_validated() {
        let mut p = default_profile();
        p.weights.insert("validation".into(), 0.1);
        assert!(score_with_profile(&record(), &[], &p).is_err());
    }
    #[test]
    fn required_fields_are_configurable() {
        let mut p = default_profile();
        p.version = "profile-2".into();
        p.required_completeness_fields = vec!["permit_number".into()];
        let s = score_with_profile(&record(), &[], &p).unwrap();
        assert_eq!(s.completeness, 0.0);
        assert_eq!(s.methodology_version, "profile-2");
    }
}

#[cfg(test)]
mod properties;
