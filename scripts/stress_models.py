#!/usr/bin/env python3
"""Bounded live checks for the OpenAI-compatible chat endpoint."""

import concurrent.futures
import json
import os
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:18080/v1/chat/completions"
MODELS = ("gigachat-4", "gigachat-3.5-ultra", "deepseek-v4.1-flash")
TOOL = {
    "type": "function",
    "function": {
        "name": "get_weather",
        "description": "Get the current weather for a city.",
        "parameters": {
            "type": "object",
            "properties": {"city": {"type": "string"}},
            "required": ["city"],
        },
    },
}


def run_case(model, kind, iteration):
    streaming = kind == "stream"
    payload = {
        "model": model,
        "stream": streaming,
        "messages": [{"role": "user", "content": "Reply briefly: what is 2 + 2?"}],
    }
    if kind == "tool":
        payload["messages"] = [
            {"role": "user", "content": "Use get_weather to check the weather in Paris. Do not guess."}
        ]
        payload["tools"] = [TOOL]
        payload["tool_choice"] = "auto"
    request = urllib.request.Request(
        BASE,
        data=json.dumps(payload).encode(),
        headers={
            "Authorization": "Bearer " + os.environ["GIGAFREE_API_KEY"],
            "Content-Type": "application/json",
        },
    )
    try:
        response = urllib.request.urlopen(request, timeout=300)
    except urllib.error.HTTPError as exc:
        # The OpenAI error envelope includes the upstream failure; the default
        # HTTPError representation only reports the status code.
        body = exc.read(4096).decode("utf-8", errors="replace")
        raise RuntimeError(f"HTTP {exc.code}: {body}") from exc
    with response:
        body = response.read().decode()
        if streaming:
            events = []
            done = False
            for line in body.splitlines():
                if not line.startswith("data:"):
                    continue
                data = line[5:].strip()
                if data == "[DONE]":
                    done = True
                elif data:
                    events.append(json.loads(data))
            if not done or not any(
                choice.get("delta", {}).get("content")
                for event in events
                for choice in event.get("choices", [])
            ):
                raise ValueError("stream missing content or [DONE]")
        else:
            result = json.loads(body)
            choices = result.get("choices", [])
            if not choices:
                raise ValueError("response has no choices")
            message = choices[0].get("message", {})
            if kind == "tool":
                calls = message.get("tool_calls") or []
                if not any(
                    call.get("function", {}).get("name") == "get_weather"
                    and isinstance(json.loads(call["function"]["arguments"]), dict)
                    for call in calls
                ):
                    raise ValueError("expected get_weather tool call with JSON arguments")
            elif not message.get("content"):
                raise ValueError("response has no content")
    return f"{model} {kind} #{iteration}"


def main():
    cases = [(model, kind, i) for model in MODELS for kind in ("chat", "stream", "tool") for i in range(1, 4)]
    failures = 0
    with concurrent.futures.ThreadPoolExecutor(max_workers=3) as executor:
        futures = {executor.submit(run_case, *case): case for case in cases}
        for future in concurrent.futures.as_completed(futures):
            try:
                print("PASS", future.result(), flush=True)
            except Exception as exc:
                failures += 1
                print("FAIL", *futures[future], repr(exc), flush=True)
    print(f"Completed {len(cases)} requests; failures: {failures}")
    if failures:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
