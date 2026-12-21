---
title: "Service mode"
description: "ai-rulez serve keeps the content scan, resolve, graph and lint API warm behind a Unix socket or a loopback TCP port, speaking newline-delimited JSON-RPC, for consumers that are not written in Go."
---

`ai-rulez serve` keeps the engine warm for a consumer that is not written in Go. It exposes the content API of
[`pkg/airulez`](/ai-rulez/content-model/) (scan, resolve, graph and lint) behind a socket, so a long-lived process in
Python, TypeScript or any other language asks questions about a repository without starting a process per question and
without embedding the Go runtime. Results are cached by content hash: scanning content that has not changed returns
from memory.

The service is built for untrusted content. It reads only below the roots you name, starts nothing but read-only
`git` commands, and bounds every request in size, time, concurrency and result size. A limit hit or a file that does
not parse is an error result; the process keeps serving.

It is not the [MCP server](/ai-rulez/mcp-server/). `ai-rulez mcp` serves an assistant over MCP and manages your
`.ai-rulez/` configuration; `ai-rulez serve` serves programs over a plain JSON protocol. Both are built on the same
engine, `pkg/airulez`, so a scan gives the same answer through either.

## Start the service

```bash
ai-rulez serve --socket /run/user/1000/ai-rulez.sock --root ~/code
```

| Flag                    | Meaning                                                                                                    |
| ----------------------- | ---------------------------------------------------------------------------------------------------------- |
| `--socket <path>`       | Unix socket to listen on, mode `0600`. A stale socket is replaced, a live one or any other file is refused. |
| `--listen <addr>`       | TCP address, loopback only (`127.0.0.1:7878`, `[::1]:7878`, `localhost:7878`).                              |
| `--allow-non-loopback`  | Let `--listen` bind another address. The protocol has no authentication.                                   |
| `--root <dir>`          | A directory requests may read; repeatable. Without a root only inline workspaces are accepted.             |
| `--max-request-bytes`   | Largest request line (default 4 MiB).                                                                       |
| `--max-result-bytes`    | Largest encoded result (default 32 MiB).                                                                    |
| `--max-concurrent`      | Requests in flight at once (default 8).                                                                     |
| `--cache-entries`       | Results the cache holds (default 64; negative disables it).                                                |
| `--request-timeout`     | Deadline of a request that names none (default 30s).                                                        |
| `--max-request-timeout` | Longest deadline a request may ask for (default 5m).                                                        |

The socket path appears only once the service accepts connections, so a client can wait for the file and connect.

At least one of `--socket` and `--listen` is required. `SIGINT` and `SIGTERM` stop the service gracefully: it closes
the listeners, cancels the requests in flight and removes the socket file.

## Protocol

The wire format is newline-delimited JSON-RPC 2.0. The client writes one JSON request per line and reads one JSON
response per line. Requests on a connection run concurrently, so responses can arrive in any order; match them by
`id`. A request without an `id` is a notification and gets no response. The machine-readable description is
[`schema/serve.v1.schema.json`](https://raw.githubusercontent.com/Goldziher/ai-rulez/main/schema/serve.v1.schema.json).
The protocol version, reported by `version`, changes only with an incompatible change.

```json
{"jsonrpc":"2.0","id":1,"method":"scan","params":{"workspace":{"dir":"/home/me/code/app"}}}
{"jsonrpc":"2.0","id":1,"result":{"fingerprint":"tree:9f2c...","cached":false,"scan":{"items":[],"scopes":[],"truncated":false,"stats":{}}}}
```

### Workspaces

A request that works on content names it in `params.workspace`, with exactly one of:

| Member  | Value                                                        | Reads                                                                                           |
| ------- | ------------------------------------------------------------ | ----------------------------------------------------------------------------------------------- |
| `dir`   | An absolute directory below a `--root`                       | The directory.                                                                                  |
| `git`   | `{"repo": "<absolute dir below a --root>", "rev": "<rev>"}`  | The tree of the revision, with no checkout. Any revision `git rev-parse` accepts.               |
| `files` | `{"<relative/path>": "<content>"}`                           | The files in the request. Paths are clean, relative and slash-separated.                         |

### Operations

Every operation that takes a workspace also takes `timeout_ms`.

| Method          | Params                                                                      | Result                                                |
| --------------- | --------------------------------------------------------------------------- | ----------------------------------------------------- |
| `scan`          | `workspace`, `limits`, `presets`, `exclude`                                 | `fingerprint`, `cached`, `scan` (a `content.Result`)  |
| `resolve`       | the scan params, `path`, `agent`, `max_entries`, `max_bytes`, `kinds`       | `fingerprint`, `cached`, `context`                    |
| `resolve_batch` | the scan params, `paths`, and the options of `resolve`                      | `fingerprint`, `cached`, `contexts` (in order)        |
| `graph`         | the scan params                                                             | `fingerprint`, `cached`, `graph`                      |
| `lint`          | `workspace` (a directory) or `document`, and `options`                      | `cached`, `report` (the `validate --format json` document) |
| `sarif`         | as `lint`                                                                   | `cached`, `sarif` (a SARIF 2.1.0 log)                 |
| `health`        | none                                                                        | `status`, uptime, connections, in-flight requests, cache statistics, limits |
| `version`       | none                                                                        | `version`, `protocol`                                 |
| `cancel`        | `id` of a request of this connection                                        | `canceled`                                            |

`scan`, `resolve`, `resolve_batch` and `graph` return the types documented in
[Content scan and load model](/ai-rulez/content-model/). `limits` can only lower the service's own scan bounds
(`max_items`, `max_file_bytes`, `max_depth`, `max_entries`, `max_import_depth`, `max_imports`). A scan cut by a limit
returns `truncated: true` and names the limits in `limits`; the result is bounded, not an error.

`lint` and `sarif` run the lint API on a directory workspace (`Project.Lint`, with the project's own `[lint]`
settings), or on one `document` (`kind`, `path`, `content`; `CheckDocument`, which needs no tree). A git or inline
workspace has no tree to lint and gives kind `unsupported`. Lint options are `only`, `skip`, `severity`, `analyzers`,
`security_only`, `profile`, `block_on` and `fail_on`; nothing that reads a baseline, starts an external scanner or
reaches the network is offered.

### Errors

A failed request answers with a JSON-RPC `error`: a `code`, a `message` for people and `data.kind`, which is what a
client switches on. `data.limit` and `data.max` name the bound for the limit kinds.

| `data.kind`         | Code   | Meaning                                                                                       |
| ------------------- | ------ | --------------------------------------------------------------------------------------------- |
| `parse_error`       | -32700 | The line is not JSON. The `id` of the response is `null`.                                     |
| `invalid_request`   | -32600 | Not a JSON-RPC 2.0 request, or the `id` is already in flight on the connection.               |
| `method_not_found`  | -32601 | Unknown method.                                                                               |
| `invalid_params`    | -32602 | A missing or unknown member, a bad path, revision, profile or option.                         |
| `request_too_large` | -32001 | The line exceeds `--max-request-bytes`. The connection stays usable.                          |
| `result_too_large`  | -32002 | The result exceeds `--max-result-bytes`; narrow the request.                                  |
| `busy`              | -32003 | `--max-concurrent` requests are running. Retry later; nothing was queued.                     |
| `timeout`           | -32004 | The deadline passed. The work was stopped.                                                    |
| `canceled`          | -32005 | The client canceled the request.                                                              |
| `workspace_denied`  | -32006 | The directory is outside every root, or the service has no root.                              |
| `workspace_invalid` | -32007 | The directory or revision does not exist or cannot be read.                                   |
| `limit_exceeded`    | -32008 | A bound of the workspace was hit: `max_depth`, `max_entries`, `max_fingerprint_bytes`, `max_inline_files`, `max_batch_paths`. |
| `unsupported`       | -32009 | The operation does not apply to that workspace.                                               |
| `failed`            | -32010 | The content could not be processed, for example a project configuration that does not parse.  |
| `internal`          | -32603 | A bug. The panic was recovered for this request only and is in the service log.               |

### Deadlines and cancellation

Every request has a deadline: `timeout_ms`, or `--request-timeout`, never more than `--max-request-timeout`. When it
passes the work stops and the response has kind `timeout`. Send `{"jsonrpc":"2.0","method":"cancel","params":{"id":1}}`
to cancel an earlier request of the same connection; the canceled request answers with kind `canceled`. Closing the
connection cancels everything it has in flight.

### Caching

A result is cached under the content it was computed from, the ai-rulez version and the options that change it, in a
least-recently-used cache of `--cache-entries` results. `cached: true` says a result came from it.

- **Inline files** are keyed by a hash of every path and content.
- **Directories** are keyed by a hash of the tree: each file's size and first `max_file_bytes`, symlinks as their
  target text, never followed. `.git` and `node_modules` are not read.
- **Git revisions** are keyed by the id of the revision's tree, so any two names of the same content share a result.
  Revisions that differ also share one when the scan reads the same thing from both: the service records what a scan
  read (listings, stats, the bytes of each file) and replays those reads on the next revision of the repository. If
  every read matches, for example because only source files changed, the earlier result is returned and nothing is
  parsed again.

`resolve`, `resolve_batch` and `graph` reuse the cached scan of the same content.

## Security model

The service is meant to read content it does not trust, so it adds no authority a request did not name.

- **Filesystem.** A directory or repository must lie below a `--root` after symlinks are resolved; `..` and a symlink
  to the outside are refused with `workspace_denied`. Inside a workspace a symlink that leaves the root is never
  followed (the scan reports `symlink_outside_root`). With no `--root` only inline workspaces work.
- **Processes.** The only program started is `git`, and only `rev-parse`, `ls-tree` and `cat-file`, with a fixed
  environment: no user or system git configuration, no prompts, none of the service's environment. Hooks, filters and
  aliases cannot run. `lint` runs with every runner denied: external scanners are off.
- **Network.** None. Remote includes and installed skills are not fetched.
- **Machine-local files.** `config.local.toml` and `.ai-rulez/local` are not read.
- **Resources.** Request size, result size, concurrent requests, the deadline, the scan limits and the bytes read to
  fingerprint a directory are bounded, and a request that hits one gets an error result. A panic is recovered per
  request.
- **Clients.** The Unix socket is `0600`: only its owner can connect. TCP has no authentication, so any local process can
  connect; that is why `--listen` refuses a non-loopback address unless you pass `--allow-non-loopback`. Prefer the
  socket, and put the socket in a directory only the intended users can enter.

The service has no credentials of its own. Run it under a user that holds none, in a container or sandbox with no
network, and mount the repositories read-only.

## Clients

A shell client with `socat` (or `nc -U`; keep stdin open until the response arrives):

```bash
SOCK=/run/user/1000/ai-rulez.sock

# version
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"version"}' | socat - UNIX-CONNECT:"$SOCK"

# resolve the context of a file in a repository at a revision
printf '%s\n' '{"jsonrpc":"2.0","id":2,"method":"resolve","params":{"workspace":{"git":{"repo":"/home/me/code/app","rev":"HEAD~3"}},"path":"services/api/handler.go"}}' \
  | socat - UNIX-CONNECT:"$SOCK" | jq '.result.context.entries[].path'
```

```bash
(printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"health"}'; sleep 1) | nc -U "$SOCK"
```

A Python client with the standard library only:

```python
import json
import socket


class AIRulez:
    def __init__(self, path):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.connect(path)
        self.io = self.sock.makefile("rw", encoding="utf-8", newline="\n")
        self.next_id = 0

    def call(self, method, **params):
        self.next_id += 1
        request = {"jsonrpc": "2.0", "id": self.next_id, "method": method, "params": params}
        self.io.write(json.dumps(request) + "\n")
        self.io.flush()
        response = json.loads(self.io.readline())  # one request in flight: the next line is ours
        if "error" in response:
            raise RuntimeError(f'{response["error"]["data"]["kind"]}: {response["error"]["message"]}')
        return response["result"]


client = AIRulez("/run/user/1000/ai-rulez.sock")
workspace = {"git": {"repo": "/home/me/code/app", "rev": "HEAD"}}
first = client.call("scan", workspace=workspace)
again = client.call("scan", workspace=workspace)  # again["cached"] is True
print(len(first["scan"]["items"]), "items,", "second scan cached:", again["cached"])
```

A client that keeps several requests in flight on one connection reads lines in a loop and matches `id`.
