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
        self.assertEqual(len(SPEC["paths"]), 4)
        self.assertEqual(EXAMPLES["capabilities"]["commands"], [])

    def test_examples(self):
        for key, schema in (
            ("capabilities", "Capabilities"),
            ("profiles", "AccessProfilePage"),
            ("subscriptions", "SubscriptionPage"),
            ("subscription", "Subscription"),
        ):
            with self.subTest(example=key):
                check(schema, EXAMPLES[key])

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


if __name__ == "__main__":
    unittest.main()
