"""Validate the proposed read interface and its synthetic positive/negative examples."""

import copy
import json
import unittest
from pathlib import Path

from jsonschema import Draft202012Validator, FormatChecker, ValidationError
from openapi_spec_validator import validate

ROOT = Path(__file__).resolve().parents[2] / "docs/contracts/bot-v1"
SPEC = json.loads((ROOT / "reads.openapi.json").read_text(encoding="utf-8"))
EXAMPLES = json.loads((ROOT / "read-examples.json").read_text(encoding="utf-8"))


def check(schema_name, value):
    schema = {"$ref": "#/components/schemas/" + schema_name, "components": SPEC["components"]}
    Draft202012Validator(schema, format_checker=FormatChecker()).validate(value)


class BotReadContract(unittest.TestCase):
    def test_openapi_and_required_authentication(self):
        validate(SPEC)
        self.assertEqual(SPEC["security"], [{"IntegrationToken": []}])
        self.assertEqual(SPEC["x-status"], "proposal")
        self.assertEqual(len(SPEC["paths"]), 5)
        self.assertEqual(EXAMPLES["capabilities"]["commands"], [])

    def test_examples(self):
        for key, schema in (
            ("capabilities", "Capabilities"),
            ("profiles", "AccessProfilePage"),
            ("profile", "AccessProfile"),
            ("subscriptions", "SubscriptionPage"),
            ("subscription", "Subscription"),
        ):
            with self.subTest(example=key):
                check(schema, EXAMPLES[key])

    def test_partial_read_capabilities_are_explicit_and_do_not_imply_other_operations(self):
        value = copy.deepcopy(EXAMPLES["capabilities"])
        value["supported_reads"] = ["access_profiles.list", "access_profiles.get"]
        check("Capabilities", value)
        value["supported_reads"] = []
        check("Capabilities", value)
        del value["supported_reads"]
        with self.assertRaises(ValidationError):
            check("Capabilities", value)

    def test_duplicate_or_invalid_read_advertisements_are_rejected(self):
        for reads in (
            ["access_profiles.get", "access_profiles.get"],
            ["invalid/operation"],
            [1],
            ["x" * 65],
            ["operation_" + str(index) for index in range(101)],
        ):
            value = copy.deepcopy(EXAMPLES["capabilities"])
            value["supported_reads"] = reads
            with self.subTest(reads=reads), self.assertRaises(ValidationError):
                check("Capabilities", value)

    def test_summaries_do_not_accept_credential_fields(self):
        value = copy.deepcopy(EXAMPLES["subscriptions"])
        value["items"][0]["links"] = {"ordinary": "https://sub.example.test/private"}
        with self.assertRaises(ValidationError):
            check("SubscriptionPage", value)

    def test_incomplete_available_usage_is_rejected(self):
        for key in ("up_bytes", "down_bytes", "measured_at"):
            value = copy.deepcopy(EXAMPLES["subscription"])
            value["usage"][key] = None
            with self.subTest(field=key), self.assertRaises(ValidationError):
                check("Subscription", value)

    def test_owner_identity_is_required(self):
        value = copy.deepcopy(EXAMPLES["subscription"])
        del value["customer_ref"]
        with self.assertRaises(ValidationError):
            check("Subscription", value)

    def test_nonpositive_revisions_are_rejected(self):
        value = copy.deepcopy(EXAMPLES["profiles"])
        value["items"][0]["revision"] = 0
        with self.assertRaises(ValidationError):
            check("AccessProfilePage", value)

    def test_unknown_statistics_remain_nullable(self):
        value = copy.deepcopy(EXAMPLES["subscription"])
        value["usage"] = {
            "up_bytes": None,
            "down_bytes": None,
            "quota_bytes": None,
            "measured_at": None,
            "availability": "unavailable",
        }
        check("Subscription", value)

    def test_group_detail_has_a_required_reference_and_direct_profile_response(self):
        operation = SPEC["paths"]["/access-profiles/{id}"]["get"]
        parameter = operation["parameters"][0]
        self.assertEqual((parameter["name"], parameter["in"], parameter["required"]), ("id", "path", True))
        schema = operation["responses"]["200"]["content"]["application/json"]["schema"]
        self.assertEqual(schema, {"$ref": "#/components/schemas/AccessProfile"})

    def test_zero_locations_unlimited_ip_and_unknown_facts_are_distinct(self):
        value = copy.deepcopy(EXAMPLES["profile"])
        value["locations"] = {"count": 0, "availability": "available"}
        value["ip_limit"] = {"mode": "unlimited", "limit": None}
        check("AccessProfile", value)
        value["locations"] = {"count": None, "availability": "unavailable"}
        value["ip_limit"] = {"mode": "unavailable", "limit": None}
        check("AccessProfile", value)

    def test_inconsistent_group_facts_are_rejected(self):
        for field, payload in (
            ("locations", {"count": None, "availability": "available"}),
            ("locations", {"count": 0, "availability": "unavailable"}),
            ("locations", {"count": True, "availability": "available"}),
            ("locations", {"count": -1, "availability": "available"}),
            ("ip_limit", {"mode": "limited", "limit": None}),
            ("ip_limit", {"mode": "limited", "limit": 0}),
            ("ip_limit", {"mode": "limited", "limit": True}),
            ("ip_limit", {"mode": "limited", "limit": 1 << 32}),
            ("ip_limit", {"mode": "unlimited", "limit": 1}),
            ("ip_limit", {"mode": "unavailable", "limit": 2}),
        ):
            value = copy.deepcopy(EXAMPLES["profile"])
            value[field] = payload
            with self.subTest(field=field, payload=payload), self.assertRaises(ValidationError):
                check("AccessProfile", value)

    def test_group_facts_are_required_and_do_not_accept_credential_fields(self):
        for field in ("locations", "ip_limit"):
            value = copy.deepcopy(EXAMPLES["profile"])
            del value[field]
            with self.subTest(field=field), self.assertRaises(ValidationError):
                check("AccessProfile", value)
        value = copy.deepcopy(EXAMPLES["profile"])
        value["credentials"] = {"uuid": "synthetic"}
        with self.assertRaises(ValidationError):
            check("AccessProfile", value)


if __name__ == "__main__":
    unittest.main()
