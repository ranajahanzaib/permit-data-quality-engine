use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, BTreeSet};
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct FieldSpec {
    pub name: String,
    pub data_type: String,
    pub nullable: bool,
    pub required: bool,
}
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
pub enum ChangeKind {
    Added,
    Removed,
    TypeChanged,
    NullabilityChanged,
    RequiredChanged,
}
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
pub enum Risk {
    Compatible,
    PotentiallyBreaking,
    Breaking,
}
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct SchemaChange {
    pub field: String,
    pub kind: ChangeKind,
    pub old: Option<FieldSpec>,
    pub new: Option<FieldSpec>,
    pub risk: Risk,
}
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct SchemaDiff {
    pub changes: Vec<SchemaChange>,
    pub classification: Risk,
}
pub fn diff(old: &[FieldSpec], new: &[FieldSpec]) -> SchemaDiff {
    let a: BTreeMap<_, _> = old.iter().map(|f| (f.name.as_str(), f)).collect();
    let b: BTreeMap<_, _> = new.iter().map(|f| (f.name.as_str(), f)).collect();
    let names: BTreeSet<_> = a.keys().chain(b.keys()).copied().collect();
    let mut changes = Vec::new();
    for name in names {
        match (a.get(name), b.get(name)) {
            (None, Some(n)) => changes.push(change(
                name,
                ChangeKind::Added,
                None,
                Some(*n),
                if n.required || !n.nullable {
                    Risk::PotentiallyBreaking
                } else {
                    Risk::Compatible
                },
            )),
            (Some(o), None) => changes.push(change(
                name,
                ChangeKind::Removed,
                Some(*o),
                None,
                Risk::Breaking,
            )),
            (Some(o), Some(n)) => {
                if o.data_type != n.data_type {
                    changes.push(change(
                        name,
                        ChangeKind::TypeChanged,
                        Some(*o),
                        Some(*n),
                        Risk::Breaking,
                    ));
                }
                if o.nullable != n.nullable {
                    changes.push(change(
                        name,
                        ChangeKind::NullabilityChanged,
                        Some(*o),
                        Some(*n),
                        if n.nullable {
                            Risk::Compatible
                        } else {
                            Risk::PotentiallyBreaking
                        },
                    ));
                }
                if o.required != n.required {
                    changes.push(change(
                        name,
                        ChangeKind::RequiredChanged,
                        Some(*o),
                        Some(*n),
                        if n.required {
                            Risk::PotentiallyBreaking
                        } else {
                            Risk::Compatible
                        },
                    ));
                }
            }
            _ => {}
        }
    }
    let classification = if changes.iter().any(|c| c.risk == Risk::Breaking) {
        Risk::Breaking
    } else if changes.iter().any(|c| c.risk == Risk::PotentiallyBreaking) {
        Risk::PotentiallyBreaking
    } else {
        Risk::Compatible
    };
    SchemaDiff {
        changes,
        classification,
    }
}
fn change(
    name: &str,
    kind: ChangeKind,
    old: Option<&FieldSpec>,
    new: Option<&FieldSpec>,
    risk: Risk,
) -> SchemaChange {
    SchemaChange {
        field: name.into(),
        kind,
        old: old.cloned(),
        new: new.cloned(),
        risk,
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    fn f(n: &str, t: &str, null: bool, req: bool) -> FieldSpec {
        FieldSpec {
            name: n.into(),
            data_type: t.into(),
            nullable: null,
            required: req,
        }
    }
    #[test]
    fn reports_breaking_removal_and_type_change() {
        let d = diff(
            &[
                f("id", "string", false, true),
                f("date", "date", true, false),
            ],
            &[f("id", "integer", false, true)],
        );
        assert_eq!(d.classification, Risk::Breaking);
        assert_eq!(d.changes.len(), 2);
    }
    #[test]
    fn nullable_addition_is_compatible() {
        assert_eq!(
            diff(&[], &[f("extra", "string", true, false)]).classification,
            Risk::Compatible
        );
    }
}

#[cfg(test)]
mod properties;
