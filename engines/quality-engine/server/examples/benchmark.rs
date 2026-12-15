use permit_contract::{FieldMapping, MappingConfig, NormalizeRequest, Operator};
use serde_json::json;
use std::{hint::black_box, process::Command, time::Instant};

fn measure(name: &str, count: usize, work: impl FnOnce()) -> serde_json::Value {
    let start = Instant::now();
    work();
    let seconds = start.elapsed().as_secs_f64();
    json!({"operation": name, "operations": count, "seconds": seconds,
        "operationsPerSecond": count as f64 / seconds})
}

fn main() {
    let count: usize = std::env::var("BENCH_RECORDS")
        .unwrap_or_else(|_| "10000".into())
        .parse()
        .expect("BENCH_RECORDS must be an integer");
    assert!(
        (2..=1_000_000).contains(&count),
        "BENCH_RECORDS must be between 2 and 1000000"
    );
    let mapping = MappingConfig {
        version: "1".into(),
        fields: vec![
            FieldMapping {
                source: "permit".into(),
                target: "permit_number".into(),
                operator: Operator::Trim,
            },
            FieldMapping {
                source: "date".into(),
                target: "issuance_date".into(),
                operator: Operator::DateOnly,
            },
            FieldMapping {
                source: "address".into(),
                target: "original_address".into(),
                operator: Operator::Trim,
            },
        ],
    };
    let inputs: Vec<_> = (0..count).map(|i| NormalizeRequest {
        source_id: "benchmark".into(), municipality_id: "city".into(), source_record_id: i.to_string(),
        raw_record: serde_json::from_value(json!({"permit": format!("P-{i}"), "date": "2025-01-01", "address": format!("{i} Main Street")})).unwrap(),
        mapping: mapping.clone(),
    }).collect();
    let warm = permit_normalization::normalize(inputs[0].clone()).unwrap();
    black_box(permit_validation::validate(&warm, "1"));
    black_box(permit_entity_resolution::compare(&warm, &warm));
    let mut records = Vec::with_capacity(count);
    let normalization = measure("normalization", count, || {
        for input in inputs {
            records.push(permit_normalization::normalize(input).unwrap());
        }
    });
    let validation = measure("validation", count, || {
        for record in &records {
            black_box(permit_validation::validate(record, "1"));
        }
    });
    let matching = measure("duplicate_matching", count - 1, || {
        for pair in records.windows(2) {
            black_box(permit_entity_resolution::compare(&pair[0], &pair[1]));
        }
    });
    let rss = Command::new("ps")
        .args(["-o", "rss=", "-p", &std::process::id().to_string()])
        .output()
        .ok()
        .and_then(|out| String::from_utf8(out.stdout).ok())
        .and_then(|s| s.trim().parse::<u64>().ok());
    println!(
        "{}",
        json!({"datasetRecords": count, "logicalParallelism": std::thread::available_parallelism().ok().map(usize::from),
        "os": std::env::consts::OS, "architecture": std::env::consts::ARCH, "residentKiB": rss,
        "measurements": [normalization, validation, matching]})
    );
}
