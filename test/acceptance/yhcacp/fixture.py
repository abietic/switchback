"""Generate the synthetic evidence pack for Argus lets-quant-report.v1."""
import csv
import io
from datetime import date, timedelta
from hashlib import sha256
import json


def stage(root, *, include_table=False):
    dates = [
        date(2024, 1, 1) + timedelta(days=offset)
        for offset in range(362)
        if (date(2024, 1, 1) + timedelta(days=offset)).weekday() < 5
    ]
    cases = (
        ("configured-costs", "Configured costs", 110, 6, {}),
        ("high-friction", "High friction", 108, 4,
         dict(commission_rate=0.005, minimum_commission=2, sell_tax_rate=0.001, slippage_bps=12)),
        ("delayed-execution", "Delayed execution", 105, 3,
         dict(execution_delay_trading_days=1, slippage_bps=8)),
    )
    facts = dict(experiment_input_id=sha256(b"synthetic-lets-quant-input").hexdigest(),
                 case_count=len(cases), cases={}, execution_scenarios=[])
    rows = []
    for name, label, final, trades, overrides in cases:
        output = root / f"{name}.csv"
        with output.open("w", newline="") as stream:
            writer = csv.writer(stream, lineterminator="\n")
            writer.writerow(("date", "nav", "cash", "drawdown", "risk_frozen", "positions"))
            writer.writerows((day, nav, 100, 0, "false", 0) for day, nav in
                             zip(dates, [100] * (len(dates) - 1) + [final], strict=True))
        facts["cases"][name] = dict(label=label, filled_trade_count=trades,
                                    source_sha256=sha256(output.read_bytes()).hexdigest())
        facts["execution_scenarios"].append(dict(name=name, **overrides))
        rows.append(f"| {label} | {final - 100}.000% | 0.000% | {trades} |")
    facts["result_sha256"] = sha256(
        "".join(case["source_sha256"] for case in facts["cases"].values()).encode()
    ).hexdigest()
    (root / "facts.json").write_text(json.dumps(facts, indent=2) + "\n", encoding="utf-8")
    metrics = "\n".join(["| Scenario | Return | Drawdown | Fills |", "| --- | --- | --- | --- |", *rows])
    summary = "# Synthetic lets-quant report\n\n" + metrics
    good = summary + (
        "\n\n## Frozen evidence\n\n"
        f"Experiment input {facts['experiment_input_id']}\n\nResult {facts['result_sha256']}\n\n"
        "高摩擦和延迟执行分别低 200.00 和 500.00 个基点。\n\n"
        "| Scenario | Execution overrides |\n| --- | --- |\n"
        "| High friction | `commission_rate=0.005` `minimum_commission=2` `sell_tax_rate=0.001` `slippage_bps=12` |\n"
        "| Delayed execution | `execution_delay_trading_days=1` `slippage_bps=8` |"
    )
    bad = good.replace(f"Experiment input {facts['experiment_input_id']}", "[Evidence](delivery-manifest.json)")
    bad = bad.replace("500.00 个基点", "450.00 个基点")
    for version, body in ((1, bad), (2, good)):
        if include_table:
            basis_points = "450.00" if version == 1 else "500.00"
            body += ("\n\n## Frozen review metrics\n\n~~~csv\n"
                     f"Metric,Value\nDelayed execution shortfall (bp),{basis_points}\n~~~")
        (root / f"report-v{version}.md").write_text(body + "\n", encoding="utf-8")


def stage_named_reports(root):
    first = root / "report-v1.md"
    revised = root / "report-v2.md"
    bodies = {"A": b"# Independent report A\n\n" + revised.read_bytes().strip(),
              "B": first.read_bytes().strip()}
    # Deliberately reverse input order. The report key, not position, identifies a series.
    reports = [{"key": key, "markdown": bodies[key].decode("utf-8")} for key in ("B", "A")]
    first.write_text(":::switchback-reports-v1\n" + json.dumps(reports, ensure_ascii=False) + "\n", encoding="utf-8")
    return bodies


def expected_metric_table(report):
    """Read the named acceptance fixture's own CSV with an independent parser."""
    marker = b"## Frozen review metrics\n\n~~~csv\n"
    _, found, content = report.partition(marker)
    if not found:
        return None
    csv_text, closing, _ = content.partition(b"\n~~~")
    if not closing:
        raise ValueError("missing metric table fence in acceptance fixture")
    return list(csv.reader(io.StringIO(csv_text.decode("utf-8")), strict=True))


def stage_api_migration(root):
    fields = ("check_id", "expected", "observed")
    checks = [
        ("status-code", "200", "200"),
        ("health-schema", "v2", "v2"),
        ("pagination-cursor", "present", "present"),
    ]

    def table(rows):
        output = io.StringIO(newline="")
        writer = csv.writer(output, lineterminator="\n")
        writer.writerow(fields)
        writer.writerows(rows)
        return output.getvalue()

    evidence = table(checks).encode()
    digest = sha256(evidence).hexdigest()
    change = "synthetic-service-api-migration"
    (root / "checks.csv").write_bytes(evidence)
    (root / "facts.json").write_text(json.dumps({
        "schema_version": "api-migration-checks.facts.v1", "change_ref": change,
        "checks_sha256": digest, "check_count": len(checks),
    }) + "\n", encoding="utf-8")
    first = [checks[0], ("health-schema", "v2", "v1")]
    for version, rows in ((1, first), (2, checks)):
        report = (f"# 接口迁移检查报告\n\n变更标识 {change}\n\n冻结检查记录 SHA-256 `{digest}`\n\n"
                  f"## Frozen review metrics\n\n~~~csv\n{table(rows)}~~~\n")
        (root / f"report-v{version}.md").write_text(report, encoding="utf-8")
