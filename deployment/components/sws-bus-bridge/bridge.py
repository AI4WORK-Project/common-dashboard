# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
"""Bus-to-SWS bridge: validated messages from a semantic topic -> SWS -> a decisions topic."""
import json
import logging
import os
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from kafka import KafkaConsumer, KafkaProducer

from convert import MissingInput, parse_inputs, to_sws_request

ENV = os.environ.get
BOOTSTRAP = ENV("KAFKA_BOOTSTRAP_SERVER", "kafka:9092")
INPUT_TOPIC = ENV("BRIDGE_INPUT_TOPIC", "agri.box.requests.semantic")
OUTPUT_TOPIC = ENV("BRIDGE_OUTPUT_TOPIC", "agri.sws.decisions")
KEY = ENV("BRIDGE_KEY", "agri:boxId")
INPUTS = parse_inputs(ENV("BRIDGE_INPUTS", "distanceToCentralCollectionPoint=agri:distanceToCollectionPoint,"
                          "fatigueLevelOfWorker=agri:fatigueLevel,droneBatteryLevel=agri:batteryLevel,"
                          "isDroneCurrentlyAvailable=agri:isAvailable"))
SWS_URL = ENV("SWS_URL", "http://sws:8080") + "/sliding-decision"
RETRY_SECONDS = 5

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
log = logging.getLogger("sws-bus-bridge")
state = {"ready": False, "decided": 0, "skipped": 0, "swsReachable": True}


class Health(BaseHTTPRequestHandler):
    def do_GET(self):
        ok = state["ready"] and self.path in ("/", "/health")
        body = json.dumps({"status": "up" if ok else "starting", "inputTopic": INPUT_TOPIC,
                           "outputTopic": OUTPUT_TOPIC, **state}).encode()
        self.send_response(200 if ok else 503)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


def ask_sws(request):
    """SWS's answer, or None for a request SWS refuses. Waits while SWS is unreachable: no message is lost."""
    data = json.dumps(request).encode()
    while True:
        try:
            req = urllib.request.Request(SWS_URL, data, {"Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=30) as resp:
                state["swsReachable"] = True
                return json.load(resp)
        except urllib.error.HTTPError as e:
            if e.code < 500:
                log.warning("SWS refused the request (%s): %s", e.code, e.read()[:300])
                return None
            reason = f"HTTP {e.code}"
        except (urllib.error.URLError, OSError) as e:
            reason = str(e)
        state["swsReachable"] = False
        log.warning("SWS not reachable (%s); retrying in %ss", reason, RETRY_SECONDS)
        time.sleep(RETRY_SECONDS)


def main():
    threading.Thread(target=ThreadingHTTPServer(("", 8080), Health).serve_forever, daemon=True).start()
    consumer = KafkaConsumer(INPUT_TOPIC, bootstrap_servers=BOOTSTRAP, group_id=ENV("BRIDGE_GROUP_ID", "sws-bus-bridge"),
                             enable_auto_commit=False, auto_offset_reset="earliest")
    producer = KafkaProducer(bootstrap_servers=BOOTSTRAP)
    log.info("reading %s, writing %s, SWS at %s", INPUT_TOPIC, OUTPUT_TOPIC, SWS_URL)
    while True:
        batches = consumer.poll(timeout_ms=1000)
        state["ready"] = bool(consumer.assignment())
        for records in batches.values():
            for msg in records:
                handle(msg, producer)
                consumer.commit()


def handle(msg, producer):
    try:
        key, request = to_sws_request(json.loads(msg.value), INPUTS, KEY)
    except (ValueError, MissingInput) as e:  # json errors are ValueErrors too
        state["skipped"] += 1
        log.warning("skipped offset %s: %s", msg.offset, e)
        return
    answer = ask_sws(request)
    if answer is None:
        state["skipped"] += 1
        return
    out = {"id": key, "inputs": request["slidingDecisionInputParameters"],
           "decision": answer.get("slidingDecisionOutputParameters")}
    producer.send(OUTPUT_TOPIC, json.dumps(out).encode(), key=str(key).encode() if key is not None else None,
                  headers=msg.headers or None)
    producer.flush()
    state["decided"] += 1
    log.info("decided %s", out["id"])


if __name__ == "__main__":
    main()
