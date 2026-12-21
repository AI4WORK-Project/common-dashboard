# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Run: python3 -m unittest discover -s components/sws-bus-bridge
import unittest

from convert import MissingInput, parse_inputs, to_sws_request

AGRI = "https://ontology.ai4work.eu/agri#"
INPUTS = parse_inputs("distanceToCentralCollectionPoint=agri:distanceToCollectionPoint,"
                      " fatigueLevelOfWorker=agri:fatigueLevel, droneBatteryLevel=agri:batteryLevel,"
                      "isDroneCurrentlyAvailable=agri:isAvailable")


def message(compact):
    p = (lambda n: "agri:" + n) if compact else (lambda n: AGRI + n)
    ctx = {"agri": AGRI, "xsd": "http://www.w3.org/2001/XMLSchema#"} if compact else {}
    return {"@context": ctx, "@graph": [
        {"@id": "d:agri/drone/d-1", p("batteryLevel"): {"@type": "xsd:integer", "@value": "15"},
         p("isAvailable"): {"@type": "xsd:boolean", "@value": "true"}},
        {"@id": "d:agri/transport/box-0019", p("boxId"): "box-0019",
         p("distanceToCollectionPoint"): {"@type": "xsd:decimal", "@value": "180"}},
        {"@id": "d:agri/worker/w-03", p("fatigueLevel"): {"@type": "xsd:integer", "@value": "90"}},
    ]}


class ToSwsRequest(unittest.TestCase):
    expected = {"decisionStatus": "Sliding Decision Request", "slidingDecisionInputParameters": {
        "distanceToCentralCollectionPoint": 180.0, "fatigueLevelOfWorker": 90.0,
        "droneBatteryLevel": 15.0, "isDroneCurrentlyAvailable": 1.0}}

    def test_compact_message(self):
        self.assertEqual(to_sws_request(message(True), INPUTS, "agri:boxId"), ("box-0019", self.expected))

    def test_expanded_message_from_a_bus_without_the_prefix(self):
        self.assertEqual(to_sws_request(message(False), INPUTS, AGRI + "boxId"), ("box-0019", self.expected))

    def test_false_becomes_zero(self):
        m = message(True)
        m["@graph"][0]["agri:isAvailable"]["@value"] = "false"
        self.assertEqual(to_sws_request(m, INPUTS, "agri:boxId")[1]["slidingDecisionInputParameters"]
                         ["isDroneCurrentlyAvailable"], 0.0)

    def test_missing_input_is_named(self):
        m = message(True)
        del m["@graph"][2]["agri:fatigueLevel"]
        with self.assertRaisesRegex(MissingInput, "fatigueLevelOfWorker"):
            to_sws_request(m, INPUTS, "agri:boxId")

    def test_bad_input_spec_is_refused(self):
        with self.assertRaisesRegex(ValueError, "name=property"):
            parse_inputs("fatigueLevelOfWorker")


if __name__ == "__main__":
    unittest.main()
