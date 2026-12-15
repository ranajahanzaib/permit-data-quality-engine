use super::*;
use permit_contract::{FieldMapping, MappingConfig};
use proptest::prelude::*;
use serde_json::json;

fn request(a: &str, b: &str) -> NormalizeRequest {
    NormalizeRequest {
        source_id: "city".into(),
        municipality_id: "city".into(),
        source_record_id: "1".into(),
        raw_record: serde_json::from_value(json!({"a":a,"b":b})).unwrap(),
        mapping: MappingConfig {
            version: "1".into(),
            fields: vec![
                FieldMapping {
                    source: "a".into(),
                    target: "permit_number".into(),
                    operator: Operator::Trim,
                },
                FieldMapping {
                    source: "b".into(),
                    target: "original_address".into(),
                    operator: Operator::Copy,
                },
            ],
        },
    }
}
proptest! {
    #[test]
    fn fingerprint_is_stable_under_mapping_order(a in ".{0,40}", b in ".{0,40}") {
        let input = request(&a, &b);
        let mut reordered = input.clone();
        reordered.mapping.fields.reverse();
        let first = normalize(input).unwrap();
        let second = normalize(reordered).unwrap();
        prop_assert_eq!(first.content_fingerprint, second.content_fingerprint);
        prop_assert_eq!(first.fields, second.fields);
    }
    #[test]
    fn decimal_normalization_is_idempotent(n in 0u32..1_000_000, fraction in 0u16..1000) {
        let input = format!("\x24{n:08}.{fraction:03}");
        let normalized = normalize_decimal(&input).unwrap();
        prop_assert_eq!(normalize_decimal(&normalized), Some(normalized));
    }
    #[test]
    fn supported_dates_canonicalize(year in 1900u32..2100, month in 1u32..13, day in 1u32..29) {
        let input = format!("{month:02}/{day:02}/{year:04}");
        let expected = format!("{year:04}-{month:02}-{day:02}");
        prop_assert_eq!(parse_date(&input), Some(expected.clone()));
        prop_assert_eq!(parse_date(&expected), Some(expected));
    }
}
