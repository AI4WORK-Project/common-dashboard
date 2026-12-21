# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
"""Turns a validated JSON-LD message from the semantic bus into an SWS request."""


# The AI4Work vocabularies, for messages whose @context does not name them; the message's own context wins.
AI4WORK_PREFIXES = {
    "agri": "https://ontology.ai4work.eu/agri#",
    "msws": "https://ontology.ai4work.eu/msws#",
    "sws": "https://ontology.ai4work.eu/sws#",
}


class MissingInput(ValueError):
    pass


def parse_inputs(spec):
    """'swsName=property,...' -> {swsName: property}; property is a prefixed name or a full IRI."""
    inputs = {}
    for part in filter(None, (p.strip() for p in spec.split(","))):
        name, sep, prop = part.partition("=")
        if not sep or not name.strip() or not prop.strip():
            raise ValueError(f"bad input '{part}': write name=property, e.g. fatigueLevelOfWorker=agri:fatigueLevel")
        inputs[name.strip()] = prop.strip()
    return inputs


def _expand(term, prefixes):
    prefix, sep, local = term.partition(":")
    return prefixes[prefix] + local if sep and prefix in prefixes else term


def _number(value):
    value = value.get("@value") if isinstance(value, dict) else value
    if isinstance(value, bool) or value in ("true", "false"):
        return 1.0 if value in (True, "true") else 0.0
    return float(value)


def _find(nodes, prop):
    for node in nodes:
        if prop in node:
            return node[prop]
    return None


def to_sws_request(message, inputs, key):
    """-> (value of `key`, SWS /sliding-decision request body). Raises MissingInput."""
    ctx = message.get("@context", {})
    prefixes = dict(AI4WORK_PREFIXES)
    if isinstance(ctx, dict):
        prefixes.update({k: v for k, v in ctx.items() if isinstance(v, str)})
    nodes = [{_expand(k, prefixes): v for k, v in n.items()} for n in message.get("@graph", [message])]
    params = {}
    for name, prop in inputs.items():
        value = _find(nodes, _expand(prop, prefixes))
        if value is None:
            raise MissingInput(f"{name}: no {prop} in the message")
        params[name] = _number(value)
    key_value = _find(nodes, _expand(key, prefixes))
    key_value = key_value.get("@value") if isinstance(key_value, dict) else key_value
    return key_value, {"decisionStatus": "Sliding Decision Request", "slidingDecisionInputParameters": params}
