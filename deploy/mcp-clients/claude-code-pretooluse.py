#!/usr/bin/env python3
"""Claude Code PreToolUse hook: ask skill-wiki-mcp whether a tool call is ready.

Calls skill_resolve_for_tool and denies the call when it returns ready: false,
telling the agent which prerequisites to read and the context_id to pass to
prerequisite_ack. Python 3 standard library only. See README.md in this folder.

Environment:
  SKILL_WIKI_URL          http://host:port/mcp (default http://127.0.0.1:8080/mcp)
  SKILL_WIKI_TOKEN        the token, or
  SKILL_WIKI_TOKEN_FILE   a file holding it (default ~/.config/skill-wiki/token)
  SKILL_WIKI_WORKSPACE    workspace to resolve in (default: the token's default)
  SKILL_WIKI_SERVER_NAME  this server's name in Claude Code (default skill-wiki); its tools are never gated
  SKILL_WIKI_HOOK_FAIL_OPEN=1  allow calls when the server cannot be asked (default: deny)

Built-in tools map to server "builtin" (Bash -> builtin/bash); MCP tools
mcp__<server>__<tool> map to <server>/<tool>. One context per Claude Code
session is kept in $XDG_STATE_HOME/skill-wiki-hook/<session>.json.
"""
import json, os, sys, urllib.request

def post(url, token, body, sid=None):
    h = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
         "Authorization": "Bearer " + token}
    if sid:
        h["Mcp-Session-Id"] = sid
    req = urllib.request.Request(url, json.dumps(body).encode(), h)
    with urllib.request.urlopen(req, timeout=15) as r:
        sid = r.headers.get("Mcp-Session-Id") or sid
        raw = r.read().decode()
    msg = None
    for line in raw.splitlines():
        if line.startswith("data:"):
            msg = json.loads(line[5:])
    if msg is None and raw.strip():
        msg = json.loads(raw)
    return sid, msg

class Client:
    def __init__(self, url, token):
        self.url, self.token = url, token
        self.sid, _ = post(url, token, {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": "skill-wiki-hook", "version": "1"}}})
        post(url, token, {"jsonrpc": "2.0", "method": "notifications/initialized"}, self.sid)
        self.n = 1

    def call(self, tool, args):
        self.n += 1
        _, m = post(self.url, self.token, {"jsonrpc": "2.0", "id": self.n, "method": "tools/call",
                                           "params": {"name": tool, "arguments": args}}, self.sid)
        r = m.get("result") or {}
        if "error" in m or r.get("isError"):
            raise RuntimeError(json.dumps(m.get("error") or r.get("content"), ensure_ascii=False))
        return r.get("structuredContent") or json.loads(r["content"][0]["text"])

def decide(decision, reason):
    print(json.dumps({"hookSpecificOutput": {"hookEventName": "PreToolUse",
                                             "permissionDecision": decision,
                                             "permissionDecisionReason": reason}}))
    sys.exit(0)

def main():
    ev = json.load(sys.stdin)
    name = ev.get("tool_name", "")
    if name.startswith("mcp__"):
        parts = name.split("__", 2)
        server, tool = parts[1], (parts[2] if len(parts) > 2 else "")
    else:
        server, tool = "builtin", name.lower()
    if server == os.environ.get("SKILL_WIKI_SERVER_NAME", "skill-wiki"):
        sys.exit(0)  # never gate the calls that satisfy the prerequisites
    url = os.environ.get("SKILL_WIKI_URL", "http://127.0.0.1:8080/mcp")
    token = os.environ.get("SKILL_WIKI_TOKEN") or open(os.path.expanduser(
        os.environ.get("SKILL_WIKI_TOKEN_FILE", "~/.config/skill-wiki/token"))).read().strip()
    ws = os.environ.get("SKILL_WIKI_WORKSPACE", "")
    state_dir = os.path.join(os.environ.get("XDG_STATE_HOME", os.path.expanduser("~/.local/state")), "skill-wiki-hook")
    state = os.path.join(state_dir, (ev.get("session_id") or "default").replace("/", "_") + ".json")
    try:
        c = Client(url, token)
        ctx = None
        if os.path.exists(state):
            ctx = json.load(open(state)).get("context_id")
        if not ctx:
            args = {"task": "Claude Code session " + ev.get("session_id", "")}
            if ws:
                args["workspace"] = ws
            ctx = c.call("context_resolve", args)["context_id"]
            os.makedirs(state_dir, mode=0o700, exist_ok=True)
            json.dump({"context_id": ctx}, open(state, "w"))
        args = {"server": server, "tool": tool, "context_id": ctx}
        if ws:
            args["workspace"] = ws
        out = c.call("skill_resolve_for_tool", args)
    except Exception as e:  # server down, bad token, ...
        if os.environ.get("SKILL_WIKI_HOOK_FAIL_OPEN") == "1":
            sys.exit(0)
        decide("deny", f"skill-wiki-mcp check failed ({e}); not running {name}.")
    if out.get("ready"):
        sys.exit(0)
    pre = ", ".join(f'{p["name"]} (skill_id {p["skill_id"]})' for p in out.get("prerequisites", []))
    decide("deny", f"skill-wiki: {name} is not ready. Missing: {'; '.join(out.get('missing', []))}. "
                   f"Read each prerequisite with skill_get, do what it says, then call prerequisite_ack "
                   f"with context_id {ctx}, the skill_id and status \"completed\". Prerequisites: {pre}")

main()
