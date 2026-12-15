use permit_contract::CanonicalPermit;
use serde::{Deserialize, Serialize};
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct MatchEvidence {
    pub jurisdiction_agreement: bool,
    pub permit_number_similarity: f64,
    pub address_similarity: f64,
    pub parcel_agreement: bool,
    pub date_proximity: f64,
    pub category_agreement: bool,
    pub geographic_proximity: f64,
    pub score: f64,
    pub requires_human_review: bool,
    pub rationale: Vec<String>,
}
pub fn block_key(r: &CanonicalPermit) -> Option<String> {
    let jurisdiction = r.municipality_id.trim().to_lowercase();
    let permit = value(r, "permit_number").map(normalize)?;
    if jurisdiction.is_empty() || permit.is_empty() {
        return None;
    }
    Some(format!(
        "{jurisdiction}|permit:{}",
        permit.chars().take(6).collect::<String>()
    ))
}
pub fn compare(a: &CanonicalPermit, b: &CanonicalPermit) -> MatchEvidence {
    let jurisdiction = a.municipality_id.eq_ignore_ascii_case(&b.municipality_id);
    let permit = similarity(value(a, "permit_number"), value(b, "permit_number"));
    let address = similarity(
        value(a, "normalized_address").or_else(|| value(a, "original_address")),
        value(b, "normalized_address").or_else(|| value(b, "original_address")),
    );
    let parcel = value(a, "parcel_identifier")
        .zip(value(b, "parcel_identifier"))
        .is_some_and(|(x, y)| normalize(x) == normalize(y));
    let category = value(a, "permit_category")
        .zip(value(b, "permit_category"))
        .is_some_and(|(x, y)| x.eq_ignore_ascii_case(y));
    let date = proximity(value(a, "issuance_date"), value(b, "issuance_date"));
    let geo = geo_proximity(a, b);
    let mut rationale = Vec::new();
    if !jurisdiction {
        rationale.push("Jurisdictions differ; automatic linking is suppressed.".into());
    }
    if permit > 0.8 {
        rationale.push("Permit numbers are similar.".into());
    }
    if parcel {
        rationale.push("Parcel identifiers agree.".into());
    }
    if address > 0.9 {
        rationale.push(
            "Normalized addresses are similar; address alone is insufficient to merge.".into(),
        );
    }
    if category {
        rationale.push("Mapped categories agree.".into());
    }
    let score = if !jurisdiction {
        0.0
    } else {
        (permit * 0.30
            + address * 0.20
            + if parcel { 0.25 } else { 0.0 }
            + date * 0.10
            + if category { 0.05 } else { 0.0 }
            + geo * 0.10)
            * 100.0
    };
    MatchEvidence {
        jurisdiction_agreement: jurisdiction,
        permit_number_similarity: permit,
        address_similarity: address,
        parcel_agreement: parcel,
        date_proximity: date,
        category_agreement: category,
        geographic_proximity: geo,
        score: score.round(),
        requires_human_review: score >= 45.0 && score < 90.0,
        rationale,
    }
}
fn value<'a>(r: &'a CanonicalPermit, k: &str) -> Option<&'a str> {
    r.fields.get(k)?.as_str()
}
fn normalize(s: &str) -> String {
    s.chars()
        .filter(|c| c.is_alphanumeric())
        .flat_map(char::to_lowercase)
        .collect()
}
fn similarity(a: Option<&str>, b: Option<&str>) -> f64 {
    let (Some(a), Some(b)) = (a, b) else {
        return 0.0;
    };
    let a = normalize(a);
    let b = normalize(b);
    if a.is_empty() && b.is_empty() {
        return 0.0;
    }
    let distance = levenshtein(&a, &b);
    1.0 - distance as f64 / a.len().max(b.len()) as f64
}
fn levenshtein(a: &str, b: &str) -> usize {
    let mut prev: Vec<usize> = (0..=b.chars().count()).collect();
    for (i, ca) in a.chars().enumerate() {
        let mut cur = vec![i + 1; b.chars().count() + 1];
        for (j, cb) in b.chars().enumerate() {
            cur[j + 1] = (prev[j + 1] + 1)
                .min(cur[j] + 1)
                .min(prev[j] + usize::from(ca != cb));
        }
        prev = cur;
    }
    *prev.last().unwrap_or(&0)
}
fn proximity(a: Option<&str>, b: Option<&str>) -> f64 {
    if a.is_some() && a == b { 1.0 } else { 0.0 }
}
fn geo_proximity(a: &CanonicalPermit, b: &CanonicalPermit) -> f64 {
    let coordinate = |r: &CanonicalPermit, k: &str| r.fields.get(k)?.as_str()?.parse::<f64>().ok();
    let (Some(lat1), Some(lon1), Some(lat2), Some(lon2)) = (
        coordinate(a, "latitude"),
        coordinate(a, "longitude"),
        coordinate(b, "latitude"),
        coordinate(b, "longitude"),
    ) else {
        return 0.0;
    };
    let dlat = (lat2 - lat1).to_radians();
    let dlon = (lon2 - lon1).to_radians();
    let h = (dlat / 2.0).sin().powi(2)
        + lat1.to_radians().cos() * lat2.to_radians().cos() * (dlon / 2.0).sin().powi(2);
    let km = 6371.0 * 2.0 * h.sqrt().asin();
    (1.0 - km / 10.0).clamp(0.0, 1.0)
}
#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::BTreeMap;
    fn rec(permit: &str, address: &str) -> CanonicalPermit {
        let mut f = BTreeMap::new();
        f.insert(
            "permit_number".into(),
            serde_json::Value::String(permit.into()),
        );
        f.insert(
            "original_address".into(),
            serde_json::Value::String(address.into()),
        );
        CanonicalPermit {
            contract_version: "1".into(),
            source_id: "s".into(),
            municipality_id: "city".into(),
            source_record_id: permit.into(),
            permit_number: Some(permit.into()),
            fields: f,
            unmapped_fields: BTreeMap::new(),
            field_lineage: BTreeMap::new(),
            content_fingerprint: "f".into(),
            mapping_version: "m".into(),
        }
    }
    #[test]
    fn same_address_without_other_evidence_is_not_merge() {
        let m = compare(&rec("100", "10 Main St"), &rec("900", "10 Main St"));
        assert!(m.score < 45.0);
        assert!(!m.requires_human_review);
    }
    #[test]
    fn jurisdiction_is_a_candidate_boundary() {
        assert_eq!(
            block_key(&rec("100001A", "a")),
            block_key(&rec("100001B", "b"))
        );
    }
}

#[cfg(test)]
mod properties;
