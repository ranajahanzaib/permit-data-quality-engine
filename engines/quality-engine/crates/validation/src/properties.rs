use super::*;
use proptest::prelude::*;
use serde_json::json;
use std::collections::BTreeMap;

fn record(lat: f64, lon: f64) -> CanonicalPermit {
    CanonicalPermit {
        contract_version: "1".into(),
        source_id: "s".into(),
        municipality_id: "c".into(),
        source_record_id: "r".into(),
        permit_number: None,
        fields: BTreeMap::from([
            ("latitude".into(), json!(lat)),
            ("longitude".into(), json!(lon)),
        ]),
        unmapped_fields: BTreeMap::new(),
        field_lineage: BTreeMap::new(),
        content_fingerprint: "f".into(),
        mapping_version: "m".into(),
    }
}
proptest! {
    #[test]
    fn valid_coordinates_never_raise_range_violations(lat in -90.0f64..=90.0, lon in -180.0f64..=180.0) {
        let violations=validate(&record(lat,lon),"v1");
        prop_assert!(!violations.iter().any(|v| v.rule_id=="geo.latitude_range" || v.rule_id=="geo.longitude_range"));
    }
    #[test]
    fn out_of_range_latitude_is_reported(lat in 90.1f64..1000.0) {
        prop_assert!(validate(&record(lat,0.0),"v1").iter().any(|v| v.rule_id=="geo.latitude_range"));
    }
}
