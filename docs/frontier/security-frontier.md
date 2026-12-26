# Security frontier and executable contracts

The web-content security boundary is **in-process**: tabs, frames, workers,
parsers and renderers share the browser process. There is deliberately no
Chromium-style per-tab OS sandbox. GPU and hardware video acceleration have
**separate helper boundaries** on supported desktop platforms; those helpers
must remain sandboxed and their replies must be treated as untrusted. Android
media isolation and unsafe developer overrides have different guarantees, as
recorded below and in [engine policy](../../engine/SECURITY.md).

This document is the review map, not a claim that tests prove the absence of
vulnerabilities. The [manifest](security-contracts.json) binds named contracts
to source locations and executable regression evidence. The detailed registers
state the check, its callers, the failure consequence, and the limits of the
available evidence. [Validation results](security-frontier-validation.md)
record what was actually run during this review:

| Register | Boundary | Consequence if broken |
|---|---|---|
| [Execution](security-frontier-execution.md) | Untrusted programs/data → interpreter, native code, OS services, local control and privileged UI | P1: native code execution under the user's account; also P2: privileged data/action theft |
| [Authority](security-frontier-authority.md) | One origin/document/partition → another origin's data or credentials | P2: cross-site disclosure, unauthorized actions or impersonation |
| [Resources](security-frontier-resources.md) | Untrusted size, structure and work → shared process resources | P3: process termination, unresponsiveness or resource exhaustion |

P1/P2/P3 describe the user's impact ordering, **not CVSS scores**. An entry
records its principal impact; several can apply. A race corrupting a Go string
or an unsafe pointer can turn an apparent availability defect into P1. Merely
returning a Go error or recovering a panic does not undo a privileged side
effect or establish that a partially mutated object is safe to reuse.

## Attacker inputs and trusted authority

Treat network bytes, redirects and headers; page scripts and DOM mutations;
frames, workers and service workers; images/fonts/PDF/media/shaders/Wasm;
locally opened content; persisted site data; and helper IPC replies as
untrusted. A server response, URL string, JavaScript object, rendered prompt,
or a message saying a user approved an action cannot confer browser authority.

Authority is supplied by browser-owned state: typed origin identity, storage
partition and browsing context, current document generation, permission policy,
trusted input and user activation, selected file capabilities, and
authenticated local-control sessions. Carry it independently of
attacker-provided strings. Check it at the **last consequential operation**,
including redirects, asynchronous completion and use of an object obtained
before navigation.

The trusted computing base includes the Go toolchain/runtime/standard library,
reviewed dependencies, all enforcement code in these registers and its callers,
the profile and permission stores, browser chrome, native bindings, and the OS.
Go bounds checks do not protect an incorrectly authorized operation. No
in-process check confines an attacker who already gained arbitrary native
execution in the browser. The helper sandbox does not create per-tab isolation.
A compromised same-user local program, kernel, driver or browser executable is
outside this web-attacker model. See the [threat model](../security-model.md).

## Boundaries a change must preserve

1. **Bytes to execution.** Network content is parsed in bounded Go code. JS and
   Wasm stay interpreted, and have no ambient filesystem/process/native-call
   capability. Audit `unsafe`, shared memory, syscall/FFI and new dependencies
   as
   P1 entry points. Native GPU/video work is admitted by the browser and handled
   through its designated helper; initialization failure must not silently
   choose an in-process backend.
2. **Document to document.** Compare typed origins, including opaque identity,
   not serialized `"null"` or registrable-domain strings. Recheck retained
   proxies, message delivery, storage handles, service workers and navigation
   callbacks against the current owner. Sandbox restrictions and ancestor
   context survive every forwarding layer.
3. **Request to network.** Use the request's effective origin, credentials mode,
   top-level partition and destination. Apply policy again on redirects and
   actual connection addresses. A response readable by one consumer is not
   automatically readable by scripts, a canvas, a stylesheet inspector or a
   different cache partition. A preflight for anonymous access does not grant
   credentialed access.
4. **Content to privilege.** Page code cannot manufacture trusted input, approve
   its own permissions, invoke internal-page actions, choose arbitrary local
   paths or obtain local automation authority. Bind approvals and asynchronous
   file/media/credential results to the requesting live document. Browser chrome
   displays browser-owned origin identity, not text supplied by that page.
5. **Helper to browser.** The helper is an untrusted peer even after successful
   sandbox setup. Validate frame lengths, identifiers, dimensions, ownership,
   lifetimes and shared-memory ranges before use. Bound pending work and handle
   disconnect/timeout without unsafe fallback. Test OS restrictions from inside
   the actual restricted process separately from protocol unit tests.
6. **Input to resources.** Validate arithmetic before allocation, charge the
   correct page/process budget before retaining data, and release exactly once.
   Failed/canceled work cannot mint credits. Bound recursion, output expansion,
   queue sizes and CPU work; poll cancellation in native Go work as well as JS.
   Per-object limits alone cannot bound the aggregate of many tabs or objects.

These are cross-package contracts. A correct low-level guard does not help if
one caller fails to invoke it, supplies the wrong principal, or retries without
it. Integration tests exercising the public browser route are therefore needed
alongside unit tests of the predicate/accountant.

## Running the regression gate

From the repository root:

```sh
go run ./cmd/securitycheck -check
go run ./cmd/securitycheck -report security-core.json
go run ./cmd/securitycheck -id '^AUTH-' -report security-authority.json
CGO_ENABLED=1 go run ./cmd/securitycheck -race -report security-race.json
```

`-check` validates the register, source paths and exact top-level test names;
it **does not execute tests**. The normal command runs uncached tests with
bounded package parallelism and a separate exact test filter per package. It
requires positive `go test -json` passing evidence for every selected test,
rejects skipped subtests, and fails for missing/renamed,
platform-excluded-at-build-time, failed, or skipped tests. The report lists
suite/platform exclusions explicitly; exclusions are never passing evidence.
Use `-log FILE` to choose the test log path. By default the runner prints the
path of a temporary log. `-list` displays the selection; `-p` and `-timeout`
configure concurrency and per-package timeouts. Fuzz references run their saved
seeds in this gate, not a fuzz campaign.

The default `core` suite is suitable for unattended CI without a display or
physical GPU. `native` contains tests needing the host facilities described in
the execution register. On a properly provisioned host, use:

```sh
go run ./cmd/securitycheck -suite native -report security-native.json
```

A native test that cannot establish its prerequisites must not be reported as a
pass. A green core job is **not** evidence that the actual kernel sandbox,
GPU/codec driver or another operating system was tested. Review the report's
GOOS/GOARCH, suite, race mode, exclusions and detailed test log together.

The [CI workflow](../../.github/workflows/security-frontier.yml) runs the core
gate on changes and keeps its JSON report. Scheduled checks add race testing,
the broader suite, and bounded fuzz campaigns for URL parsing, Wasm, images and
helper protocols. Repository administrators must require the core status check
if they want it to block merges. [Testing guidance](../testing.md) covers longer
fuzz campaigns, platform builds and real helper escape probes.

## Maintaining the frontier

For a change to an enforcement path or its callers:

- Identify the contract IDs and update their source paths and evidence if they
  move. New privileged APIs, parsers, native bindings and state partitions need
  a contract before they are exposed to web content.
- Include an allowed control and denied adversarial case where applicable.
  Exercise equivalent encodings, redirects, stale handles/documents, cross-site
  ancestors and other entry points rather than only the helper predicate.
- Budget tests cover the exact limit, limit+1, overflow, repeated rejection,
  cancellation and cleanup. Concurrency boundaries need race-enabled evidence;
  dangerous hang/OOM regressions need a bounded subprocess or bounded input.
- A security fix needs a deterministic test that fails on the previous behavior;
  retain any reproducing fuzz input. Run the core gate and relevant full package
  tests. Native/platform changes need evidence on the affected platform.
- Do not delete, skip or weaken a regression merely to make the gate green.
  Changing a contract requires an explicit design rationale and updated threat
  model. Expanding a source allowlist is a security review decision.

The register names important enforcement anchors and representative regression
cases; it is not a complete list of every transitively security-relevant line.
Source references cannot automatically detect a newly introduced bypass. The
architecture guards constrain selected dangerous entry points, not arbitrary
semantic equivalents. The [unsafe inventory](security-unsafe.json) lists every
production source file currently importing `unsafe` across build tags; it is an
admission list, not certification of every pointer operation. Review, fuzzing,
race testing and real-platform probes remain necessary. No finite suite can
ensure that future code has no security regressions.

## Known limits, not waived contracts

The detailed registers distinguish enforced/tested behavior from gaps. Keep the
broader [security status](../security-status.md) alongside them: it tracks such
issues as incomplete aggregate memory coverage, incomplete lifecycle coverage,
platform-specific sandbox differences, protocol/privacy limitations, and the
absence of containment after a browser-process memory-safety failure.
Historical audit statements such as "no CI" describe their audit date; the new
workflow covers only the explicitly selected tests and hosts above.

Tests added in this review do not establish exploitability of every rejected
input. In particular, PDF budget arithmetic is hardened at its public Go API;
existing parser size checks may prevent a web input from reaching int64-scale
charges. The regression protects that accounting contract regardless of caller.
