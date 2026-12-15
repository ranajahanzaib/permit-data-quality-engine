use super::*;
use proptest::prelude::*;
proptest! {
    #[test]
    fn identical_schemas_have_no_changes(names in proptest::collection::btree_set("[a-z]{1,8}",0..30)) {
        let fields:Vec<_>=names.into_iter().map(|name|FieldSpec {
            name, data_type:"text".into(), nullable:true, required:false
        }).collect();
        let result=diff(&fields,&fields);
        prop_assert!(result.changes.is_empty());
        prop_assert_eq!(result.classification,Risk::Compatible);
        let mut reordered=fields.clone(); reordered.reverse();
        prop_assert_eq!(diff(&fields,&reordered),diff(&fields,&fields));
    }
    #[test]
    fn removal_is_breaking(name in "[a-z]{1,12}") {
        let field=FieldSpec{name,data_type:"text".into(),nullable:true,required:false};
        prop_assert_eq!(diff(&[field],&[]).classification,Risk::Breaking);
    }
}
