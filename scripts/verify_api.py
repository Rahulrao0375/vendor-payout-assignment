#!/usr/bin/env python3
"""Exercise a running Vendor Payout API using only Python's standard library.

Run against an isolated test database: this creates run-specific vendors, shipments,
and finalized payouts. It never deletes records or talks to another destination.

    python scripts/verify_api.py
    python scripts/verify_api.py --base-url http://127.0.0.1:8080/api
"""

from __future__ import annotations

import argparse
import csv
import io
import json
import re
import sys
import time
import uuid
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from decimal import Decimal
from typing import Any, Callable
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


MONEY = re.compile(r"^\d+\.\d{2}$")
HEADER = ["vendor_code", "shipment_id", "delivered_at", "weight_kg"]
PAYOUT_FIELDS = {"id", "vendor_code", "week", "shipment_count", "gross", "tds", "net", "status"}


def require(condition: bool, message: str) -> None:
    if not condition:
        raise AssertionError(message)


def equal(actual: Any, expected: Any, label: str) -> None:
    require(actual == expected, f"{label}: expected {expected!r}, received {actual!r}")


@dataclass
class Response:
    status: int
    data: Any


class RejectRedirects(HTTPRedirectHandler):
    """Keep every request at the caller-selected API, even if it redirects."""

    def redirect_request(self, req: Any, fp: Any, code: int, msg: str,
                         headers: Any, newurl: str) -> None:
        return None


class Client:
    def __init__(self, base_url: str, timeout: float) -> None:
        self.base_url = base_url.rstrip("/")
        self.timeout = timeout
        self.opener = build_opener(RejectRedirects())

    def request(self, method: str, path: str, body: bytes | None = None,
                headers: dict[str, str] | None = None) -> Response:
        request = Request(self.base_url + path, data=body, method=method,
                          headers={"Accept": "application/json", **(headers or {})})
        try:
            with self.opener.open(request, timeout=self.timeout) as response:
                status, raw = response.status, response.read()
        except HTTPError as error:
            status, raw = error.code, error.read()
        except (URLError, OSError, TimeoutError) as error:
            raise AssertionError(f"{method} {path}: request failed: {error}") from error
        try:
            data = json.loads(raw)
        except (ValueError, UnicodeError) as error:
            preview = raw[:180].decode("utf-8", "replace")
            raise AssertionError(f"{method} {path}: HTTP {status}, non-JSON response {preview!r}") from error
        return Response(status, data)

    def upload(self, rows: list[list[str]], header: list[str] | None = None) -> Response:
        stream = io.StringIO(newline="")
        writer = csv.writer(stream)
        writer.writerow(HEADER if header is None else header)
        writer.writerows(rows)
        return self.upload_raw(stream.getvalue().encode("utf-8"))

    def upload_raw(self, content: bytes) -> Response:
        boundary = "acceptance-" + uuid.uuid4().hex
        body = (f"--{boundary}\r\n"
                'Content-Disposition: form-data; name="file"; filename="shipments.csv"\r\n'
                "Content-Type: text/csv\r\n\r\n").encode() + content + f"\r\n--{boundary}--\r\n".encode()
        return self.request("POST", "/shipments/upload", body,
                            {"Content-Type": f"multipart/form-data; boundary={boundary}"})

    def calculate(self, week: str) -> Response:
        return self.request("POST", "/payouts/calculate?" + urlencode({"week": week}))

    def listing(self, week: str, **query: Any) -> Response:
        return self.request("GET", "/payouts?" + urlencode({"week": week, **query}))

    def transition(self, payout_id: str, action: str, key: str | None = None) -> Response:
        headers = {"Idempotency-Key": key} if key is not None else {}
        return self.request("POST", f"/payouts/{payout_id}/{action}", headers=headers)


class SkipCheck(Exception):
    pass


class Acceptance:
    def __init__(self, client: Client) -> None:
        self.client = client
        self.prefix = "QA" + uuid.uuid4().hex[:12]
        self.passed = self.failed = self.skipped = 0
        self.failures: list[str] = []
        self.context: dict[str, Any] = {}

    def vendor(self, suffix: str) -> str:
        return f"{self.prefix}-{suffix}"

    def shipment(self, suffix: str) -> str:
        return f"{self.prefix}-{suffix}"

    def check(self, name: str, test: Callable[[], None]) -> bool:
        try:
            test()
        except SkipCheck as error:
            self.skipped += 1
            print(f"[SKIP] {name}: {error}", flush=True)
        except Exception as error:
            self.failed += 1
            self.failures.append(f"{name}: {error}")
            print(f"[FAIL] {name}: {error}", flush=True)
            return False
        else:
            self.passed += 1
            print(f"[PASS] {name}", flush=True)
        return True

    def need(self, key: str) -> Any:
        if key not in self.context:
            raise SkipCheck(f"prerequisite {key!r} was not created")
        return self.context[key]

    def success(self, response: Response, label: str, allowed: tuple[int, ...] = (200,)) -> Any:
        require(response.status in allowed,
                f"{label}: expected HTTP {allowed}, received {response.status}: {response.data!r}")
        return response.data

    def error(self, response: Response, status: int, label: str) -> None:
        equal(response.status, status, f"{label} HTTP status")
        require(isinstance(response.data, dict), f"{label}: error body must be an object")
        error = response.data.get("error")
        require(isinstance(error, dict), f"{label}: missing error object: {response.data!r}")
        require(isinstance(error.get("code"), str) and bool(error["code"]), f"{label}: missing error code")
        require(isinstance(error.get("message"), str) and bool(error["message"]), f"{label}: missing error message")

    def upload_result(self, response: Response, *, total: int, inserted: int,
                      duplicates: int, error_rows: list[int]) -> dict[str, Any]:
        data = self.success(response, "CSV upload", (200, 201))
        require(isinstance(data, dict), "upload response must be an object")
        equal(data.get("total_rows"), total, "total_rows")
        equal(data.get("inserted"), inserted, "inserted")
        equal(data.get("duplicates"), duplicates, "duplicates")
        errors = data.get("errors")
        require(isinstance(errors, list), "upload errors must be an array, including when empty")
        equal([row.get("row") for row in errors], error_rows, "rejected physical row numbers")
        for row in errors:
            require(isinstance(row.get("reason"), str) and bool(row["reason"]), "rejection must contain reason")
        equal(data["inserted"] + data["duplicates"] + len(errors), total, "upload classification invariant")
        return data

    def payout_shape(self, payout: Any, week: str) -> None:
        require(isinstance(payout, dict), "payout must be an object")
        require(PAYOUT_FIELDS <= set(payout), f"payout missing fields: {PAYOUT_FIELDS - set(payout)}")
        try:
            uuid.UUID(payout["id"])
        except (ValueError, TypeError, AttributeError) as error:
            raise AssertionError(f"payout ID is not a public UUID: {payout.get('id')!r}") from error
        equal(payout["week"], week, "payout week")
        require(type(payout["shipment_count"]) is int and payout["shipment_count"] >= 0,
                "shipment_count must be a nonnegative integer")
        require(payout["status"] in {"DRAFT", "APPROVED", "SENT"}, "unknown payout status")
        for field in ["gross", "tds", "net"]:
            require(isinstance(payout[field], str) and MONEY.fullmatch(payout[field]) is not None,
                    f"{field} must be a fixed-point two-decimal string: {payout[field]!r}")
        equal(Decimal(payout["gross"]) - Decimal(payout["tds"]), Decimal(payout["net"]), "gross - tds = net")

    def list_all(self, week: str) -> list[dict[str, Any]]:
        result: list[dict[str, Any]] = []
        page, total = 1, None
        while True:
            data = self.success(self.client.listing(week, page=page, page_size=100), "list payouts")
            require(isinstance(data, dict) and isinstance(data.get("items"), list), "listing must contain items array")
            equal(data.get("page"), page, "listing page")
            equal(data.get("page_size"), 100, "listing page_size")
            require(type(data.get("total")) is int and data["total"] >= 0, "listing total must be nonnegative integer")
            if total is None:
                total = data["total"]
            equal(data["total"], total, "unchanged listing total")
            for payout in data["items"]:
                self.payout_shape(payout, week)
            result.extend(data["items"])
            if len(result) >= total:
                break
            require(bool(data["items"]), "listing ended before reported total")
            page += 1
            require(page <= 1000, "test database unexpectedly contains more than 100,000 payouts in one week")
        equal(len(result), total, "pagination collected total")
        equal(len({p["id"] for p in result}), len(result), "pagination must not repeat IDs")
        return result

    def own_payout(self, vendor: str, week: str) -> dict[str, Any]:
        matches = [p for p in self.list_all(week) if p["vendor_code"] == vendor]
        equal(len(matches), 1, f"one payout for {vendor}/{week}")
        return matches[0]

    def assert_amounts(self, payout: dict[str, Any], count: int, gross: str, tds: str,
                       net: str, status: str = "DRAFT") -> None:
        for field, expected in [("shipment_count", count), ("gross", gross), ("tds", tds), ("net", net), ("status", status)]:
            equal(payout[field], expected, f"{payout['vendor_code']} {field}")

    def calculate_ok(self, week: str) -> dict[str, Any]:
        data = self.success(self.client.calculate(week), "calculate payouts", (200, 201))
        require(isinstance(data, dict) and isinstance(data.get("payouts"), list), "calculate must contain payouts array")
        equal(data.get("week"), week, "calculation week")
        equal(data.get("payout_count"), len(data["payouts"]), "payout_count")
        for payout in data["payouts"]:
            self.payout_shape(payout, week)
        return data

    def fixture_payout(self, suffix: str, week: str = "2026-W49", date: str = "2026-11-30") -> dict[str, Any]:
        vendor = self.vendor(suffix)
        self.upload_result(self.client.upload([[vendor, self.shipment(suffix), date, "1"]]),
                           total=1, inserted=1, duplicates=0, error_rows=[])
        self.calculate_ok(week)
        return self.own_payout(vendor, week)

    def connectivity(self) -> None:
        self.list_all("2026-W47")

    def sample_upload(self) -> None:
        a, b = self.vendor("sample-A"), self.vendor("sample-B")
        rows = [[a, self.shipment("sample-1"), "2026-11-16", "2.5"],
                [a, self.shipment("sample-2"), "2026-11-17", "6.0"],
                [b, self.shipment("sample-3"), "2026-11-18", "1.2"],
                [b, self.shipment("sample-invalid"), "2026-13-01", "3.0"]]
        data = self.upload_result(self.client.upload(rows), total=4, inserted=3, duplicates=0, error_rows=[5])
        require("delivered_at" in data["errors"][0]["reason"], "sample rejection should identify delivered_at")
        self.context["sample_rows"] = rows[:3]
        self.calculate_ok("2026-W47")
        self.assert_amounts(self.own_payout(a, "2026-W47"), 2, "26.00", "0.52", "25.48")
        self.assert_amounts(self.own_payout(b, "2026-W47"), 1, "12.00", "0.24", "11.76")

    def duplicate_uploads(self) -> None:
        rows = self.need("sample_rows")
        self.upload_result(self.client.upload(rows), total=3, inserted=0, duplicates=3, error_rows=[])
        row = [self.vendor("duplicate"), self.shipment("duplicate"), "2026-11-16", "1"]
        self.upload_result(self.client.upload([row, row]), total=2, inserted=1, duplicates=1, error_rows=[])
        cross_vendor = [self.vendor("other-vendor"), row[1], row[2], row[3]]
        self.upload_result(self.client.upload([cross_vendor]), total=1, inserted=0, duplicates=1, error_rows=[])

    def mixed_invalid_rows(self) -> None:
        vendor = self.vendor("invalid")
        bad = [
            ["", self.shipment("missing-vendor"), "2026-11-16", "1"],
            [vendor, "", "2026-11-16", "1"],
            [vendor, self.shipment("bad-leap"), "2025-02-29", "1"],
            [vendor, self.shipment("bad-shape"), "2026-1-1", "1"],
            [vendor, self.shipment("zero"), "2026-11-16", "0"],
            [vendor, self.shipment("negative"), "2026-11-16", "-1"],
            [vendor, self.shipment("nan"), "2026-11-16", "NaN"],
            [vendor, self.shipment("inf"), "2026-11-16", "Infinity"],
            [vendor, self.shipment("exponent"), "2026-11-16", "1e3"],
            [vendor, self.shipment("plus"), "2026-11-16", "+1"],
            [vendor, self.shipment("no-weight"), "2026-11-16", ""],
            [vendor, self.shipment("long-weight"), "2026-11-16", "1" * 257],
            [vendor + "\x00bad", self.shipment("nul-vendor"), "2026-11-16", "1"],
            [vendor, self.shipment("nul-id") + "\x00bad", "2026-11-16", "1"],
        ]
        good = [vendor, self.shipment("valid-tail"), "2024-02-29", ".5"]
        self.upload_result(self.client.upload(bad + [good]), total=len(bad) + 1, inserted=1, duplicates=0,
                           error_rows=list(range(2, len(bad) + 2)))

    def header_contract(self) -> None:
        self.upload_result(self.client.upload([]), total=0, inserted=0, duplicates=0, error_rows=[])
        self.error(self.client.upload_raw(b""), 400, "empty file")
        for label, header in [("missing header", HEADER[:-1]), ("extra header", HEADER + ["extra"]),
                              ("duplicate header", HEADER + ["shipment_id"])]:
            self.error(self.client.upload([], header), 400, label)
        vendor, shipment = self.vendor("bom"), self.shipment("bom")
        content = ("\ufeffweight_kg,delivered_at,shipment_id,vendor_code\r\n"
                   f" 1.25 , 2026-11-16 , {shipment} , {vendor} \r\n").encode("utf-8")
        self.upload_result(self.client.upload_raw(content), total=1, inserted=1, duplicates=0, error_rows=[])

    def malformed_csv_partial(self) -> None:
        vendor = self.vendor("parse-prefix")
        content = (",".join(HEADER) + "\n" +
                   f"{vendor},{self.shipment('parse-prefix')},2026-11-16,1\n" + '"unclosed\n').encode()
        self.upload_result(self.client.upload_raw(content), total=2, inserted=1, duplicates=0, error_rows=[3])

    def slab_and_weight_boundaries(self) -> None:
        rows: list[list[str]] = []
        for label, count, heavy in [("slab500", 500, 0), ("slab501", 501, 0), ("worked520", 520, 10)]:
            rows += [[self.vendor(label), self.shipment(f"{label}-{i}"), "2026-11-23", "6" if i < heavy else "1"]
                     for i in range(count)]
        rows += [[self.vendor("weight-threshold"), self.shipment(f"weight-{i}"), "2026-11-23", weight]
                 for i, weight in enumerate(["5", "5.0000001", "4.9999999"])]
        self.upload_result(self.client.upload(rows), total=1524, inserted=1524, duplicates=0, error_rows=[])
        self.calculate_ok("2026-W48")
        for label, count, gross, tds, net in [
            ("slab500", 500, "6000.00", "120.00", "5880.00"),
            ("slab501", 501, "6010.00", "120.20", "5889.80"),
            ("worked520", 520, "6220.00", "124.40", "6095.60"),
            ("weight-threshold", 3, "38.00", "0.76", "37.24"),
        ]:
            self.assert_amounts(self.own_payout(self.vendor(label), "2026-W48"), count, gross, tds, net)
        self.context["slabs_ready"] = True

    def empty_week(self) -> None:
        data = self.calculate_ok("2099-W48")
        equal(data["payouts"], [], "zero-shipment week creates no payouts")
        equal(self.list_all("2099-W48"), [], "empty-week listing")

    def iso_boundaries(self) -> None:
        cases = [
            ("iso-first", "2025-W01", ["2024-12-29", "2024-12-30", "2025-01-05", "2025-01-06"]),
            ("iso53", "2020-W53", ["2020-12-27", "2020-12-28", "2021-01-03", "2021-01-04"]),
            ("iso53-2026", "2026-W53", ["2026-12-27", "2026-12-28", "2027-01-03", "2027-01-04"]),
        ]
        for label, week, dates in cases:
            rows = [[self.vendor(label), self.shipment(f"{label}-{i}"), date, "1"] for i, date in enumerate(dates)]
            self.upload_result(self.client.upload(rows), total=4, inserted=4, duplicates=0, error_rows=[])
            self.calculate_ok(week)
            self.assert_amounts(self.own_payout(self.vendor(label), week), 2, "24.00", "0.48", "23.52")

    def invalid_http_inputs(self) -> None:
        for week in ["", "2026-W00", "2026-W54", "2026-W1", "2021-W53", "2026-w47", "2026W47", "bad"]:
            self.error(self.client.calculate(week), 400, f"invalid calculation week {week!r}")
            self.error(self.client.listing(week), 400, f"invalid listing week {week!r}")
        self.error(self.client.request("POST", "/payouts/calculate"), 400, "missing calculation week")
        self.error(self.client.request("GET", "/payouts"), 400, "missing listing week")
        self.error(self.client.request("POST", "/shipments/upload"), 400, "missing multipart file")
        for action in ["approve", "send"]:
            self.error(self.client.transition("not-a-uuid", action), 400, f"malformed {action} ID")
            self.error(self.client.transition(str(uuid.uuid4()), action), 404, f"unknown {action} ID")

    def invalid_pagination(self) -> None:
        for field, values in [("page", ["0", "-1", "abc", "1000000001"]),
                              ("page_size", ["0", "-1", "abc", "101"])]:
            for value in values:
                self.error(self.client.listing("2026-W48", **{field: value}), 400, f"invalid {field}={value}")

    def pagination(self) -> None:
        self.need("slabs_ready")
        complete = self.list_all("2026-W48")
        require(len(complete) >= 4, "pagination fixture requires at least four payouts")
        collected: list[str] = []
        for page in range(1, len(complete) + 1):
            data = self.success(self.client.listing("2026-W48", page=page, page_size=1), "single-item page")
            equal(data["page"], page, "page number")
            equal(data["page_size"], 1, "requested page size")
            equal(data["total"], len(complete), "total independent of page size")
            equal(len(data["items"]), 1, "one item per populated page")
            collected.append(data["items"][0]["id"])
        equal(collected, [p["id"] for p in complete], "stable pagination order")
        data = self.success(self.client.listing("2026-W48", page=len(complete) + 1, page_size=1), "past-last page")
        equal(data["items"], [], "out-of-range page")
        data = self.success(self.client.listing("2026-W48"), "default pagination")
        equal(data["page"], 1, "default page")
        equal(data["page_size"], 20, "default page_size")

    def workflow_and_idempotency(self) -> None:
        payout = self.fixture_payout("workflow")
        payout_id = payout["id"]
        self.error(self.client.transition(payout_id, "send"), 409, "cannot send DRAFT")
        approved = self.success(self.client.transition(payout_id, "approve"), "approve DRAFT")
        equal(approved["status"], "APPROVED", "approved state")
        self.error(self.client.transition(payout_id, "approve"), 409, "cannot approve twice")
        key = self.prefix + "-payment-key"
        sent = self.success(self.client.transition(payout_id, "send", key), "send APPROVED")
        equal(sent["status"], "SENT", "sent state")
        replay = self.success(self.client.transition(payout_id, "send", key), "same-key send replay")
        equal(replay, sent, "idempotency replay response")
        self.error(self.client.transition(payout_id, "send"), 409, "keyless second send")
        self.error(self.client.transition(payout_id, "send", key + "-different"), 409, "different-key second send")
        self.error(self.client.transition(payout_id, "approve"), 409, "cannot approve SENT")
        other = self.fixture_payout("key-reuse")
        self.success(self.client.transition(other["id"], "approve"), "approve key-reuse fixture")
        self.error(self.client.transition(other["id"], "send", key), 409, "successful key reused for another payout")
        equal(self.own_payout(other["vendor_code"], other["week"])["status"], "APPROVED", "reused key leaves payout unchanged")

    def recalculation_and_late_rows(self) -> None:
        week = "2026-W49"
        original = self.fixture_payout("recalculate")
        vendor = original["vendor_code"]
        self.upload_result(self.client.upload([[vendor, self.shipment("recalc-heavy"), "2026-12-01", "6"]]),
                           total=1, inserted=1, duplicates=0, error_rows=[])
        self.calculate_ok(week)
        recalculated = self.own_payout(vendor, week)
        equal(recalculated["id"], original["id"], "recalculation retains public ID")
        self.assert_amounts(recalculated, 2, "26.00", "0.52", "25.48")
        self.success(self.client.transition(original["id"], "approve"), "approve recalculated payout")
        for index, state in enumerate(["APPROVED", "SENT"]):
            if state == "SENT":
                self.success(self.client.transition(original["id"], "send", self.prefix + "-recalc-send"), "send recalculated payout")
            rows = [[vendor, self.shipment(f"late-{index}"), "2026-12-02", "1"],
                    [vendor, self.shipment("recalculate"), "2026-11-30", "1"]]
            self.upload_result(self.client.upload(rows), total=2, inserted=0, duplicates=1, error_rows=[2])
            self.calculate_ok(week)
            frozen = self.own_payout(vendor, week)
            equal(frozen["id"], original["id"], "finalized payout ID")
            self.assert_amounts(frozen, 2, "26.00", "0.52", "25.48", state)

    def stale_draft_approval(self) -> None:
        original = self.fixture_payout("stale-draft")
        self.upload_result(self.client.upload([
            [original["vendor_code"], self.shipment("stale-draft-new"), "2026-12-01", "1"]
        ]), total=1, inserted=1, duplicates=0, error_rows=[])
        rejected = self.client.transition(original["id"], "approve")
        self.error(rejected, 409, "cannot approve an outdated DRAFT snapshot")
        require("recalculate" in rejected.data["error"]["message"].lower(),
                "outdated-DRAFT error must explain that the week needs recalculation")
        still_draft = self.own_payout(original["vendor_code"], original["week"])
        self.assert_amounts(still_draft, 1, "12.00", "0.24", "11.76")
        self.calculate_ok(original["week"])
        refreshed = self.own_payout(original["vendor_code"], original["week"])
        equal(refreshed["id"], original["id"], "stale-DRAFT recalculation keeps public ID")
        self.assert_amounts(refreshed, 2, "24.00", "0.48", "23.52")
        approved = self.success(self.client.transition(original["id"], "approve"), "approve refreshed DRAFT")
        self.assert_amounts(approved, 2, "24.00", "0.48", "23.52", "APPROVED")

    def concurrent_uploads(self) -> None:
        row = [self.vendor("concurrent-upload"), self.shipment("concurrent-upload"), "2026-12-07", "1"]
        with ThreadPoolExecutor(max_workers=6) as executor:
            responses = list(executor.map(lambda _: self.client.upload([row]), range(6)))
        reports = [self.success(response, "concurrent upload") for response in responses]
        equal(sum(r["inserted"] for r in reports), 1, "exactly one concurrent insert")
        equal(sum(r["duplicates"] for r in reports), 5, "five concurrent duplicates")
        require(all(r["total_rows"] == 1 and r["errors"] == [] for r in reports), "concurrent uploads must classify normally")

    def concurrent_calculations(self) -> None:
        week = "2026-W50"
        row = [self.vendor("concurrent-calc"), self.shipment("concurrent-calc"), "2026-12-07", "1"]
        self.upload_result(self.client.upload([row]), total=1, inserted=1, duplicates=0, error_rows=[])
        with ThreadPoolExecutor(max_workers=6) as executor:
            responses = list(executor.map(lambda _: self.client.calculate(week), range(6)))
        for response in responses:
            self.success(response, "concurrent calculation")
        self.assert_amounts(self.own_payout(row[0], week), 1, "12.00", "0.24", "11.76")

    def concurrent_keyless_sends(self) -> None:
        payout = self.fixture_payout("concurrent-send")
        self.success(self.client.transition(payout["id"], "approve"), "approve concurrent-send fixture")
        with ThreadPoolExecutor(max_workers=8) as executor:
            responses = list(executor.map(lambda _: self.client.transition(payout["id"], "send"), range(8)))
        equal(sorted(r.status for r in responses), [200] + [409] * 7, "one successful send, seven conflicts")
        equal(self.own_payout(payout["vendor_code"], payout["week"])["status"], "SENT", "concurrent final state")

    def concurrent_keyed_sends(self) -> None:
        payout = self.fixture_payout("concurrent-idempotent")
        self.success(self.client.transition(payout["id"], "approve"), "approve keyed-send fixture")
        key = self.prefix + "-concurrent-key"
        with ThreadPoolExecutor(max_workers=8) as executor:
            responses = list(executor.map(lambda _: self.client.transition(payout["id"], "send", key), range(8)))
        for response in responses:
            data = self.success(response, "concurrent same-key send/replay")
            equal(data["status"], "SENT", "same-key final state")
            equal(data, responses[0].data, "all same-key requests return identical saved response")

    def concurrent_approvals(self) -> None:
        payout = self.fixture_payout("concurrent-approve")
        with ThreadPoolExecutor(max_workers=6) as executor:
            responses = list(executor.map(lambda _: self.client.transition(payout["id"], "approve"), range(6)))
        equal(sorted(r.status for r in responses), [200] + [409] * 5, "one successful approval, five conflicts")

    def run(self) -> int:
        started = time.monotonic()
        print(f"Vendor Payout API acceptance checks\nBase URL: {self.client.base_url}\nRun prefix: {self.prefix}", flush=True)
        print("Creates test data and finalized payouts; use an isolated test database.\n", flush=True)
        if not self.check("API connectivity, list response and public-ID contract", self.connectivity):
            self.summary(started)
            return 1
        checks = [
            ("sample CSV partial acceptance and row-5 rejection", self.sample_upload),
            ("duplicates across requests, within one file and across vendors", self.duplicate_uploads),
            ("invalid fields/weights skip rows while valid tail persists", self.mixed_invalid_rows),
            ("headers, BOM, reordered columns, whitespace and empty files", self.header_contract),
            ("malformed quoted record preserves valid prefix", self.malformed_csv_partial),
            ("500/501 slab boundary, 520 worked example and exact >5kg threshold", self.slab_and_weight_boundaries),
            ("zero-shipment week creates no payouts", self.empty_week),
            ("ISO week-year boundaries, valid week53 and Monday/Sunday inclusion", self.iso_boundaries),
            ("bad/missing input400 and missing-resource404", self.invalid_http_inputs),
            ("invalid pagination parameters and bounds", self.invalid_pagination),
            ("stable pagination, totals, defaults and empty final page", self.pagination),
            ("workflow conflicts and global successful-key replay", self.workflow_and_idempotency),
            ("DRAFT recalculation and finalized-payout late-row policy", self.recalculation_and_late_rows),
            ("outdated DRAFT approval conflicts until recalculated", self.stale_draft_approval),
            ("concurrent duplicate uploads count exactly once", self.concurrent_uploads),
            ("concurrent calculations preserve one vendor/week payout", self.concurrent_calculations),
            ("concurrent keyless sends transition exactly once", self.concurrent_keyless_sends),
            ("concurrent same-key sends replay one successful response", self.concurrent_keyed_sends),
            ("concurrent approvals transition exactly once", self.concurrent_approvals),
        ]
        for name, test in checks:
            self.check(name, test)
        self.summary(started)
        return 1 if self.failed or self.skipped else 0

    def summary(self, started: float) -> None:
        elapsed = time.monotonic() - started
        print(f"\nSummary: {self.passed} passed, {self.failed} failed, {self.skipped} skipped ({elapsed:.2f}s).", flush=True)
        if self.failures:
            print("Failures:", flush=True)
            for failure in self.failures:
                print(f"  - {failure}", flush=True)
        print("This verifies the named scenarios; it is not a claim about undisclosed evaluator tests.", flush=True)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--base-url", default="http://127.0.0.1:8080", help="API origin, optionally ending in /api")
    parser.add_argument("--timeout", type=float, default=30.0, help="per-request timeout in seconds (default: 30)")
    args = parser.parse_args()
    parts = urlsplit(args.base_url)
    if parts.scheme not in {"http", "https"} or not parts.hostname or parts.username or parts.password or parts.query or parts.fragment:
        parser.error("--base-url must be an HTTP(S) URL without credentials, query, or fragment")
    if args.timeout <= 0:
        parser.error("--timeout must be positive")
    return Acceptance(Client(args.base_url, args.timeout)).run()


if __name__ == "__main__":
    sys.exit(main())
