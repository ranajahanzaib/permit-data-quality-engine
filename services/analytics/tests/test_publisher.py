import json

from permitsignal_analytics.publisher import _to_row


def test_to_row_keeps_canonical_and_confidence_fields_as_deterministic_json():
    row = _to_row({
        "source_id": "city-permits", "source_record_id": "row-1", "fields": {"permit_number": "P-1"},
        "violations": [{"severity": "warning"}], "confidence": {"score": 82.5, "methodology_version": "1.0.0"},
    })
    assert json.loads(row["permit_fields_json"]) == {"permit_number": "P-1"}
    assert json.loads(row["violations_json"]) == [{"severity": "warning"}]
    assert row["confidence_score"] == 82.5
    assert row["methodology_version"] == "1.0.0"


def test_json_encoding_is_stable():
    first = _to_row({"fields": {"z": 1, "a": 2}, "violations": [], "confidence": {}})
    second = _to_row({"fields": {"a": 2, "z": 1}, "violations": [], "confidence": {}})
    assert first["permit_fields_json"] == second["permit_fields_json"]
