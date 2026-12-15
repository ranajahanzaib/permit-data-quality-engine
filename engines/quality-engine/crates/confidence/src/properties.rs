use super::*;
use proptest::prelude::*;
use serde_json::json;
proptest! {
    #[test]
    fn score_is_bounded_and_repeatable(bits in proptest::collection::vec(any::<bool>(), 5)) {
        let mut record = CanonicalPermit {
            contract_version: "1".into(),
            source_id: "s".into(),
            municipality_id: "c".into(),
            source_record_id: "r".into(),
            permit_number: None,
            fields: BTreeMap::new(),
            unmapped_fields: BTreeMap::new(),
            field_lineage: BTreeMap::new(),
            content_fingerprint: "f".into(),
            mapping_version: "m".into(),
        };
        for (field, present) in default_profile().required_completeness_fields.iter().zip(bits) {
            if present { record.fields.insert(field.clone(), json!("value")); }
        }
        let a = score(&record, &[]);
        let b = score(&record, &[]);
        prop_assert!((0.0..=100.0).contains(&a.score));
        prop_assert!((0.0..=100.0).contains(&a.completeness));
        prop_assert_eq!(a, b);
    }
}
