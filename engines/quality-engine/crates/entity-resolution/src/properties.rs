use super::*;
use proptest::prelude::*;
use serde_json::json;
use std::collections::BTreeMap;
fn record(permit: &str, city: &str) -> CanonicalPermit {
    CanonicalPermit {
        contract_version: "1".into(),
        source_id: "s".into(),
        municipality_id: city.into(),
        source_record_id: permit.into(),
        permit_number: Some(permit.into()),
        fields: BTreeMap::from([("permit_number".into(), json!(permit))]),
        unmapped_fields: BTreeMap::new(),
        field_lineage: BTreeMap::new(),
        content_fingerprint: "f".into(),
        mapping_version: "m".into(),
    }
}
proptest! {
    #[test]
    fn comparisons_are_symmetric_and_bounded(a in "[A-Za-z0-9]{1,24}", b in "[A-Za-z0-9]{1,24}") {
        let a=record(&a,"city"); let b=record(&b,"city");
        let x=compare(&a,&b); let y=compare(&b,&a);
        prop_assert!((0.0..=100.0).contains(&x.score));
        prop_assert_eq!(x.score,y.score);
    }
    #[test]
    fn different_jurisdictions_never_match(id in "[A-Z0-9]{1,20}") {
        prop_assert_eq!(compare(&record(&id,"a"),&record(&id,"b")).score,0.0);
    }
}
