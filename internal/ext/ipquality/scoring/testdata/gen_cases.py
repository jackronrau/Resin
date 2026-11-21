"""Print reference cases from the local Python IP quality scripts."""

import ast
import json
import math
from pathlib import Path
import sys


REFERENCE_DIR = Path("/var/lib/eenv-agent/ip_quality")


def load_summary_score():
    source = REFERENCE_DIR / "live_ip_quality.py"
    tree = ast.parse(source.read_text(encoding="utf-8"), filename=str(source))
    definitions = {
        node.name: node for node in tree.body if isinstance(node, ast.FunctionDef)
    }
    score_module = ast.Module(
        body=[definitions["_num"], definitions["_official_summary_score"]],
        type_ignores=[],
    )
    namespace = {"math": math}
    exec(compile(score_module, str(source), "exec"), namespace)
    return namespace["_official_summary_score"]


def scores(*values):
    return [
        {"source": f"source{index}", "value": value}
        for index, value in enumerate(values, start=1)
    ]


def main():
    sys.dont_write_bytecode = True
    sys.path.insert(0, str(REFERENCE_DIR))
    import ip_type

    summary_score = load_summary_score()
    score_inputs = [
        scores(),
        scores(40),
        scores(0, 100),
        scores(10, 40, 90),
        scores(14, 80, 0, 30, 20),
        scores(0, 0, 0),
        scores(100, 100, 100),
        scores(33, 33, 33),
        scores(70.75, 6.5, 55.125),
        scores(25.5, 25.5, 25.5),
        scores(25.5004, 25.5004, 25.5004),
        scores(101, 101, 101),
        scores(-10, -10, -10),
        scores(12, True, None, 41, "99", 20),
        scores(False, None, "100"),
        scores(0) + [{"source": "dbip", "value": 100}],
        scores(0) + [{"source": "ping0", "value": 100}],
        scores(0) + [{"source": "ippure", "value": 100}],
    ]
    usage_inputs = [
        None,
        ["is_mobile"],
        {},
        {"is_mobile": True, "is_datacenter": True, "company": {"type": "isp"}},
        {"is_mobile": False, "is_datacenter": True, "company": {"type": "isp"}},
        {"is_mobile": 1, "is_datacenter": "true", "company": {"type": "hosting"}},
        {"company": {"type": " ISP "}, "asn": {"type": "hosting"}},
        {"company": {"type": "education"}},
        {"company": {"type": "government"}},
        {"company": {"type": "banKing"}},
        {"company": {"type": "bankİng"}},
        {"company": {"type": "\x1cbusiness\x1f"}},
        {"company": {"type": " \t"}, "asn": {"type": "hosting"}},
        {"company": {"type": "unknown"}, "asn": {"type": "isp"}},
        {"company": {"type": False}, "asn": {"type": "ISP"}},
        {"company": "isp", "asn": []},
    ]
    merge_inputs = [
        {"old": None, "new": {"usage": "hosting", "is_native": None}},
        {"old": {"usage": "mobile", "is_native": True}, "new": {"is_native": None}},
        {
            "old": {"usage": "hosting", "is_native": True, "checked_at": 30},
            "new": {"usage": "business", "is_native": False, "checked_at": 0},
        },
        {
            "old": {"asn_type": None, "source": "first"},
            "new": {"asn_type": "isp", "source": "", "company_type": None},
        },
        {"old": {"details": {"a": 1, "b": 2}}, "new": {"details": {"a": 3}}},
        {"old": {"usage": "residential"}, "new": {}},
    ]
    cases = {
        "summary_score": [
            {"input": value, "expected": summary_score(value)} for value in score_inputs
        ],
        "derive_usage": [
            {"input": value, "expected": ip_type.derive_usage(value)}
            for value in usage_inputs
        ],
        "merge": [
            {"input": value, "expected": ip_type.merge(**value)}
            for value in merge_inputs
        ],
    }
    print(json.dumps(cases, sort_keys=True, indent=2, allow_nan=False))


if __name__ == "__main__":
    main()
