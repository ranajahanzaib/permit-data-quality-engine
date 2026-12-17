use chrono::NaiveDate;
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
    pub description_similarity: f64,
    pub valuation_agreement: f64,
    pub classification: String,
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
        .is_some_and(|(x, y)| !normalize(x).is_empty() && normalize(x) == normalize(y));
    let category = value(a, "permit_category")
        .zip(value(b, "permit_category"))
        .is_some_and(|(x, y)| x.eq_ignore_ascii_case(y));
    let date = proximity(value(a, "issuance_date"), value(b, "issuance_date"));
    let geo = geo_proximity(a, b);
    let description = similarity(value(a, "work_description"), value(b, "work_description"));
    let valuation = a
        .fields
        .get("declared_valuation")
        .and_then(number)
        .zip(b.fields.get("declared_valuation").and_then(number))
        .filter(|(x, y)| {
            *x > 0.0
                && *y > 0.0
                && value(a, "currency").is_some()
                && value(a, "currency") == value(b, "currency")
        })
        .map(|(x, y)| (1.0 - (x - y).abs() / x.max(y)).clamp(0.0, 1.0))
        .unwrap_or(0.0);
    let parent = value(a, "parent_permit_number")
        .zip(value(b, "permit_number"))
        .is_some_and(|(x, y)| normalize(x) == normalize(y))
        || value(b, "parent_permit_number")
            .zip(value(a, "permit_number"))
            .is_some_and(|(x, y)| normalize(x) == normalize(y));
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
    let mut score = if !jurisdiction {
        0.0
    } else {
        (permit * 0.30
            + address * 0.20
            + if parcel { 0.25 } else { 0.0 }
            + date * 0.10
            + if category { 0.05 } else { 0.0 }
            + geo * 0.07
            + description * 0.02
            + valuation * 0.01)
            * 100.0
    };
    if jurisdiction && permit == 1.0 && !parent {
        score = score.max(75.0);
    }
    let classification = if !jurisdiction {
        "distinct"
    } else if parent {
        "parent_child"
    } else if a.content_fingerprint == b.content_fingerprint && !a.content_fingerprint.is_empty() {
        "identical"
    } else if score >= 75.0 && permit > 0.8 {
        "potential_duplicate"
    } else if score >= 45.0 {
        "conflicting_representation"
    } else if parcel || address > 0.9 {
        "related_distinct"
    } else {
        "distinct"
    };
    MatchEvidence {
        jurisdiction_agreement: jurisdiction,
        permit_number_similarity: permit,
        address_similarity: address,
        parcel_agreement: parcel,
        date_proximity: date,
        category_agreement: category,
        geographic_proximity: geo,
        description_similarity: description,
        valuation_agreement: valuation,
        classification: classification.into(),
        score: score.round(),
        requires_human_review: matches!(
            classification,
            "identical" | "potential_duplicate" | "conflicting_representation"
        ),
        rationale,
    }
}
fn number(v: &serde_json::Value) -> Option<f64> {
    v.as_f64()
        .or_else(|| v.as_str()?.parse().ok())
        .filter(|n: &f64| n.is_finite())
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
    let a: String = normalize(a).chars().take(256).collect();
    let b: String = normalize(b).chars().take(256).collect();
    if a.is_empty() && b.is_empty() {
        return 0.0;
    }
    let distance = levenshtein(&a, &b);
    1.0 - distance as f64 / a.chars().count().max(b.chars().count()) as f64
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
    let parse = |v: Option<&str>| NaiveDate::parse_from_str(v?, "%Y-%m-%d").ok();
    match (parse(a), parse(b)) {
        (Some(a), Some(b)) => {
            (1.0 - (a - b).num_days().unsigned_abs() as f64 / 30.0).clamp(0.0, 1.0)
        }
        _ => 0.0,
    }
}
fn geo_proximity(a: &CanonicalPermit, b: &CanonicalPermit) -> f64 {
    let coordinate = |r: &CanonicalPermit, k: &str| r.fields.get(k).and_then(number);
    let (Some(lat1), Some(lon1), Some(lat2), Some(lon2)) = (
        coordinate(a, "latitude"),
        coordinate(a, "longitude"),
        coordinate(b, "latitude"),
        coordinate(b, "longitude"),
    ) else {
        return 0.0;
    };
    if !(-90.0..=90.0).contains(&lat1)
        || !(-90.0..=90.0).contains(&lat2)
        || !(-180.0..=180.0).contains(&lon1)
        || !(-180.0..=180.0).contains(&lon2)
    {
        return 0.0;
    }
    let dlat = (lat2 - lat1).to_radians();
    let dlon = (lon2 - lon1).to_radians();
    let h = (dlat / 2.0).sin().powi(2)
        + lat1.to_radians().cos() * lat2.to_radians().cos() * (dlon / 2.0).sin().powi(2);
    let km = 6371.0 * 2.0 * h.clamp(0.0, 1.0).sqrt().asin();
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
            content_fingerprint: format!("f-{permit}"),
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
    fn exact_permit_is_reviewable_and_parent_is_distinct() {
        let a = rec("P-1234", "10 Main");
        let mut b = rec("P-1234", "20 Main");
        b.content_fingerprint = "different".into();
        assert_eq!(compare(&a, &b).classification, "potential_duplicate");
        b.fields
            .insert("permit_number".into(), serde_json::json!("P-1235"));
        b.fields
            .insert("parent_permit_number".into(), serde_json::json!("P-1234"));
        assert_eq!(compare(&a, &b).classification, "parent_child");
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
