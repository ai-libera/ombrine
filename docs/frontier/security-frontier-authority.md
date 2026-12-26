# Authority security frontier

Reviewed 2026-12-26. These contracts identify in-process web authority
boundaries and executable regression evidence. They supplement [engine
policy](../../engine/SECURITY.md), [guidelines](../security-guidelines.md) and
[status](../security-status.md); they do not replace them.

Web content intentionally shares the browser process: there is no
Chromium-style per-tab sandbox. GPU and hardware-video helpers are separately
sandboxed on supported desktop platforms. The boundaries below rely on trusted
Go code carrying document identities and policy, not on treating page-supplied
strings as authority. P2 means cross-site or host-data disclosure/unauthorized
access if the invariant fails; P1 native RCE and P3 resource exhaustion have
separate frontier coverage. A passing test is evidence for its stated path, not
a claim of exhaustive security.

## AUTH-01: Effective origin identity (P2)

Origins compare canonical tuples or opaque identities; identical serialization
cannot grant another document authority. URL parsing must agree with origin
extraction.

**Boundary and attacker input.** Hostile URLs (including blob inner URLs),
sandbox flags and blank/srcdoc creators cross the document-principal boundary.

**Enforcement.** `origin.FromURL`, `Origin.SameOrigin`, `Origin.Key`;
`Page.newDocIn`; WindowProxy checks in `webapi/frames.go`. Paths:
`internal/origin/origin.go`, `internal/whatwgurl/url.go`, `engine/doc.go`,
`webapi/frames.go`.

**Regression evidence.** `./internal/origin`: `TestTupleOrigins`,
`TestOpaqueOrigins`, `TestBlobInnerURLParser`; `./engine`:
`TestInheritedAndOpaqueOrigins`, `TestPostMessageOpaqueTargets`.

**Limitations.** The origin constructor assumes callers supply parsed browser
URLs. The zero key must not be used as an equality shortcut. File documents
intentionally have opaque identities; their storage exception is separate.

## AUTH-02: Navigation and document lifetime (P2)

Page navigation carries the source document and target browsing context;
javascript execution and stale window references cannot acquire a replacement
document’s origin.

**Boundary and attacker input.** Links, forms, location assignment, named
frames, detached handles and queued tasks cross browsing-context and lifecycle
boundaries.

**Enforcement.** `allowedToNavigate`, `jsURLAllowed`, `docState.navigateFrom`,
`docState.current`, `navigationAllowed`. Paths: `engine/navsec.go`,
`engine/doc.go`, `engine/policy.go`, `webapi/frames.go`.

**Regression evidence.** `./engine`: `TestJavascriptNavigationEntryPoints`,
`TestJavascriptNavigationSameOrigin`, `TestSandboxTopNavigation`,
`TestReauditStaleReferencesAfterNavigation`, `TestBFCacheTimersAndTasksFrozen`.

**Limitations.** BFCache retains document identity while freezing execution; it
is not destruction. Tests cover representative stale handles and frozen timers,
not every async API or interleaving. Browser-initiated navigation intentionally
has different authority.

## AUTH-03: CORS, preflight and redirect credentials (P2)

Readable cross-origin responses require the applicable CORS grant; unsafe
requests require preflight before side effects. Cached grants cannot upgrade
anonymous requests to credentialed requests.

**Boundary and attacker input.** Attacker response headers, redirect chains,
request methods and headers cross the network-to-script and credential-send
boundaries.

**Enforcement.** `secfetch.Fetch`, `preflight`, `pfKey`, `preflightAllowed`,
`Check`; fetch/XHR adapters. Paths: `internal/secfetch/secfetch.go`,
`webapi/network_fetch.go`, `webapi/network_xhr.go`.

**Regression evidence.** `./internal/secfetch`: `TestSameOriginAndNoCORS`,
`TestOpaqueOriginIsCrossOriginWithItsURL`, `TestCredentialsInclude`,
`TestCrossOriginRedirectTaintsOrigin`, `TestPreflightCacheIsolation`,
`TestFrontierPreflightCredentialEscalation` (new).

**Limitations.** CORS is not a prohibition on all cross-origin writes: simple
requests and opaque no-cors loads remain allowed. Module imports currently use
same-origin credentials instead of inheriting root use-credentials
(engine/SECURITY.md).

## AUTH-04: Policy and resource provenance (P2)

CSP restrictions apply before blocked destinations are contacted; canvas/CSSOM
access depends on recorded fetch provenance, and cross-origin isolation
requires policy checks. SRI and destination MIME checks must succeed before
fetched code or styles are used.

**Boundary and attacker input.** CSP headers/meta, redirects, crossorigin
attribute changes and opaque media bytes cross execution-policy and script-read
boundaries.

**Enforcement.** `cspGate`, `cspSecfetch`; image/sheet provenance in
`engine/resfetch.go`; COEP/CORP glue in `engine/coi.go`. `docState.sriAllowed`
and preload SRI checks reject mismatched/unreadable content; destination MIME
checks refuse executable/style type confusion. Paths: `engine/csp.go`,
`engine/resfetch.go`, `engine/coi.go`, `webapi/csp.go`, `engine/sri.go`,
`webapi/security.go`.

**Regression evidence.** `./engine`: `TestCSPRedirectHopNotContacted`,
`TestCSPSandboxDirective`, `TestCanvasCrossOriginAttributeToggle`,
`TestStyleSheetProvenance`, `TestCOICORPRedirectBlocked`,
`TestSRIScriptsAndStyles`, `TestSRIPreloadReuseAndFailedImport`,
`TestStrictClassicScriptMIME`, `TestStrictStyleSheetMIME`; `./webapi`:
`TestCSPConnectSrc`, `TestCSPEval`.

**Limitations.** CSP report-uri/report-to delivery remains unimplemented;
violations reach events and console. Embedder privileged evaluation is
intentionally exempt from synchronous CSP string compilation checks. COOP/COEP
do not create an OS address-space boundary.

## AUTH-05: Cookie authority and partitioning (P2)

Cookie URL scope, SameSite context, HttpOnly/Secure restrictions and the
schemeful top-level partition jointly govern cookie reads and writes.

**Boundary and attacker input.** Set-Cookie and document.cookie from
cross-site, opaque and nested A-B-A documents cross site-state boundaries.

**Enforcement.** `CookieJar.CookieHeader`, `SetCookiesFromResponse`,
`DocumentCookieIn`, `CookiePartitionKey`; engine supplies effective cookie
context. Paths: `netload/cookies.go`, `netload/cookiepartition.go`,
`webapi/document.go`, `engine/host.go`.

**Regression evidence.** `./netload`: `TestCookiesPartitionMode`,
`TestCookiesAllowModeCHIPS`, `TestCookiesBlockMode`,
`TestSecCookiesLeaveSecureAloneAndValidation`; `./engine`:
`TestIsolationEngineCrossSiteSrcdocSameSiteBypass`.

**Limitations.** Cookie jars deliberately use cookie host/domain rules rather
than document-origin equality. Storage Access grants and explicit preferences
can allow unpartitioned third-party cookies; they are reviewed policy
exceptions.

## AUTH-06: Storage, cache and clearing isolation (P2)

Storage and network caches use trusted origin/top-level/profile keys; clearing
a scope revokes its grants and stale work must not resurrect cleared state.

**Boundary and attacker input.** Third-party documents, container/private
switches, data clearing and pending disk writes cross storage and profile
boundaries.

**Enforcement.** `host.storageKey`, profile storage buckets and
`StorageAccess`; `NetworkState` partitioned caches and clearing. Paths:
`engine/storagekey.go`, `profile/buckets.go`, `profile/privacy.go`,
`profile/profile.go`, `netload/netstate.go`.

**Regression evidence.** `./engine`: `TestStoragePartitioning`,
`TestStorageOpaqueOriginsDenied`; `./profile`: `TestContainerIsolation`,
`TestContainerClearRevokesStorageAccess`,
`TestSRDiskCacheSupersededClearNoResurrection`; `./netload`:
`TestSecCachePartitionCrossSiteAndAnon`, `TestDNSCachePartitionsAndClear`.

**Limitations.** These are representative state types, not proof of every
background persistence path. Private/container isolation is logical within one
address space; regular-profile bookmark sharing is an explicit product
exception.

## AUTH-07: File and local network access (P2)

Page-originated requests cannot turn into browser-authorized local file reads
or reach prohibited address classes via redirects, cached DNS or pooled
connections.

**Boundary and attacker input.** file URLs, symlinks, redirects, DNS answers,
cached responses and pool reuse cross web-to-host authority boundaries.

**Enforcement.** `navigationAllowed`, `subresourceAllowed`; Loader file policy
and local-network checks at connection use; strict egress policy. Paths:
`engine/policy.go`, `netload/filepolicy.go`, `netload/localnet.go`.

**Regression evidence.** `./engine`:
`TestWebPageCannotNavigateToPrivilegedURLs`, `TestBadPortsAndLocalNetwork`;
`./netload`: `TestFileFetchFromFileDocument`, `TestFileProtectedPaths`,
`TestLocalNetworkDNSRebinding`, `TestLocalNetworkNoPooledBypass`,
`TestStrictEgress`.

**Limitations.** Browser-initiated file navigation is allowed by design outside
strict egress. AllowPrivateNetwork and dial overrides are trusted
embedding/test hooks, not page-controlled settings. File path race protections
differ by OS; this suite is not a cross-OS native proof.

## AUTH-08: Capture permissions and revocation (P2)

Capture requires a current secure document, embedding permission and a live
prompt or grant; navigation and revocation end authority even when the
replacement URL is identical.

**Boundary and attacker input.** Page capture requests, delayed UI decisions,
reloaded frames and permission changes cross document-to-device authority
boundaries.

**Enforcement.** `docState.captureGate`, `secureContextChain`,
`pageCapture.decided`, `capReq.finish` and capture revocation. Paths:
`engine/permissions.go`, `engine/capture.go`, `engine/capturestate.go`,
`engine/permpolicy.go`.

**Regression evidence.** `./engine`: `TestCaptureNoUIDenies`,
`TestCaptureInsecureAndOpaque`, `TestCapturePermissionsPolicyFrames`,
`TestCaptureRevokeEndsCapture`, `TestCaptureDocumentGoneBeforeDecision`,
`TestFrontierCaptureSameURLReplacement` (new).

**Limitations.** The new regression uses synthetic devices and verifies stale
approval cannot persist a grant, open a camera, settle or cancel the new
prompt. Native device backends, UI spoofing and desktop portals need separate
platform evidence.

## AUTH-09: HTTP credential scope (P2)

HTTP authentication and authenticated cache entries stay bound to the
authorized origin, path, context and credentials; redirects must not propagate
Authorization across origins.

**Boundary and attacker input.** 401 challenges, userinfo, mixed-case
Authorization headers and cross-site redirect chains cross credential
disclosure boundaries.

**Enforcement.** `AuthCache` and authentication fetch hooks; HTTP redirect
header filtering and credentialed cache keys. Paths:
`netload/httpauth_fetch.go`, `netload/httpauth_cache.go`, `netload/http.go`,
`engine/httpauth.go`.

**Regression evidence.** `./netload`: `TestHTTPAuthStoredCredentialsScope`,
`TestHTTPAuthNoPromptCrossOriginFrame`,
`TestAuthorizationNonCanonicalCrossOriginRedirect`,
`TestHTTPCacheAuthedPerCredentials`, `TestSecHTTPAuthCrossSiteRedirectChain`.

**Limitations.** Basic authentication depends on the transport; this contract
does not strengthen legacy protocol cryptography. Auth credentials are session
memory state; native password-vault storage is covered separately.

## AUTH-10: WebAuthn caller and ceremony authority (P2)

Passkey operations bind the effective secure origin, RP suffix, container,
permissions policy and current ceremony; callbacks for closed documents cannot
retain authority.

**Boundary and attacker input.** Attacker RP IDs, nested frame requests,
delayed decisions and credential signals cross account/container boundaries.

**Enforcement.** `webauthn.CallerDomain`, `ResolveRPID`; `docState.pkCaller`,
`pkNewCeremony`, `pkCeremony.end`. Paths: `webauthn/rpid.go`,
`engine/passkey.go`, `webapi/credentials.go`.

**Regression evidence.** `./webauthn`: `TestRPID`; `./engine`:
`TestNeonPasskeyFramesPolicyAndMicrotasks`,
`TestNeonPasskeyPageCloseWithdrawsPrompt`,
`TestIsolationCrossContainerPasskeySignalMutation`.

**Limitations.** This verifies caller authorization and lifecycle only, not
cryptographic security. TestRPID contains allowed suffix controls and rejects
public/private suffixes, IPs, noncanonical Unicode/percent encodings and
trailing-dot substitutions.

## AUTH-11: RTC network and privacy policy (P2)

ICE candidates and server addresses obey address policy; proxied-only mode
cannot open direct UDP or leak local DNS, and relay-only mode cannot publish
direct candidates.

**Boundary and attacker input.** STUN/TURN URLs, remote candidates and incoming
connectivity checks cross network destination and local-address privacy
boundaries.

**Enforcement.** `addrRefused`, `remoteRefused`, `serverRefused`, candidate
parsing and proxied TURN dialing. Paths: `rtc/ice/policy.go`,
`rtc/ice/sock.go`, `rtc/ice/candidate.go`, `rtc/policy.go`.

**Regression evidence.** `./rtc/ice`: `TestPolicyIPHandling`,
`TestRemoteCandidatePolicy`, `TestSecProxiedOnlyTURNNoLocalDNSLeak`,
`TestSecProxiedOnlyAndRelayOnlyNoMDNS`, `TestNoAnswerOutOfScope`.

**Limitations.** Virtual-network tests cover enforcement without real devices
or public network services. Default ICE may use permitted private interfaces;
proxied-only and relay-only are separate policies. mDNS names hide literal host
addresses, not all network metadata.

## AUTH-12: Service worker script and client authority (P2)

Registration and scope are bound to a secure origin and storage key;
intercepted fetches and worker imports retain CSP/COEP/CORP constraints, and
worker lifetime is explicitly owned.

**Boundary and attacker input.** Worker script URLs, scope widening, redirect
imports, generated responses and controlled-client navigation cross persistent
background authority boundaries.

**Enforcement.** `Window.swKey`, `SWRegistry`, service-worker
registration/client methods and fetch interception; engine profile registry
wiring. Paths: `webapi/sw_container.go`, `webapi/sw_registry.go`,
`webapi/sw_scope.go`, `webapi/sw_fetch.go`, `engine/serviceworker.go`.

**Regression evidence.** `./webapi`: `TestSWRegisterActivateFetch`,
`TestSWUpdateAndSkipWaiting`, `TestSWRegisterErrors`,
`TestSecServiceWorkerRegisterCSPAndTT`, `TestSecSWInterceptFetchCOEPCORP`,
`TestSecSWImportScriptsRedirectCSPAndCOEP`,
`TestSecSWStorageKeyBroadcastIsolation`; `./engine`:
`TestServiceWorkerPrivate`.

**Limitations.** Tests cover scope rejection, valid registration,
private-profile clearing and activation/update lifecycle. They do not prove
every update race or shutdown interleaving. Service workers are intentionally
independent of an individual page lifetime; they must not retain a dead page as
their registry host.

## AUTH-13: Database, cache and messaging scope (P2)

IndexedDB and Cache API access require valid storage authority;
BroadcastChannel routing is partitioned and unambiguous, while MessagePort
authority is explicitly transferred and closed.

**Boundary and attacker input.** Opaque contexts, shared channel names,
embedded NULs, transferred ports and closed documents cross persistent-state
and inter-realm delivery boundaries.

**Enforcement.** `host.storageKey`, IndexedDB/CacheStorage window bindings,
messaging transfer/close handling and storage namespace keys. Paths:
`engine/storagekey.go`, `webapi/idb.go`, `webapi/cachestorage.go`,
`webapi/messaging.go`.

**Regression evidence.** `./engine`: `TestCacheStoragePartitioning`,
`TestCacheStorageWorkerAndSandbox`; `./webapi`: `TestIDBOpaqueOriginDenied`,
`TestIDBWindowCloseReleases`, `TestCacheStorageOpaqueOrigin`,
`TestMessagePortSemantics`, `TestBroadcastChannelIsolation`,
`TestStorageNamespaceBroadcastChannel`,
`TestSecBroadcastChannelNULKeyCollision`.

**Limitations.** MessagePort is a transferable capability and may intentionally
connect different origins; it is not restricted like BroadcastChannel. Tests
verify observable scope/transfer behavior, not all structured-clone types or
every pending transaction during deletion.

## AUTH-14: Password autofill origin and user intent (P2)

Saved logins are offered only to the authorized current origin and eligible
visible fields after trusted user interaction; a changed document or
hidden/replaced control must be revalidated.

**Boundary and attacker input.** Login forms, focus/click events, changed field
geometry, HTTP downgrades and origin-shaped strings cross saved-credential
disclosure boundaries.

**Enforcement.** `docState.afOrigin` and autofill candidate/selection checks;
vault login origin normalization; password internal-page actions. Paths:
`engine/autofill.go`, `profile/vault/vault.go`,
`engine/internalpages_passwords.go`.

**Regression evidence.** `./engine`: `TestAutofillNeedsUserGesture`,
`TestAutofillOriginRules`, `TestAutofillNotInFrames`,
`TestAutofillDropdownRevalidated`, `TestWebPageCannotDrivePasswordsPage`;
`./profile/vault`: `TestNormalizeOrigin`, `TestSRNormalizeOriginSecurity`.

**Limitations.** This is authorization testing only. Native keyring handling,
vault cryptography, password generation and compromise of a permitted page
after fill are outside this contract. The current policy deliberately refuses
password autofill in frames.

## AUTH-15: Transport trust and downgrade policy (P2)

HTTPS verifies certificates; HSTS is learned only over verified transport;
changed trust invalidates earlier connection authority, and mixed active
content is blocked.

**Boundary and attacker input.** Server certificates, STS response headers,
HTTP subresources and preconnected sessions cross network trust and
secure-context boundaries.

**Enforcement.** `NewTLSConfig`, `NetworkState.SetExtraRoots`, HSTS processing,
`MixedContentPolicy` and generation-stamped transport pools. Paths:
`netload/tlsconfig.go`, `netload/trust.go`, `netload/hsts.go`,
`netload/mixed.go`, `netload/pools.go`.

**Regression evidence.** `./netload`: `TestTLSVerification`, `TestHSTSStore`,
`TestHSTSIgnoredWithoutVerifiedChain`, `TestMixedContentPolicy`,
`TestMixedContentLoader`, `TestPreconnectAcrossTrustChangeNotReused`;
`./engine`: `TestWebSocketMixedContentBlocked`.

**Limitations.** These are functional policy tests, not cryptanalysis or proof
of platform trust-store behavior. Loopback potentially-trustworthy exemptions
and explicit user-added roots are intentional. The host OS trust-store and
production certificate ecosystem are not simulated completely.

## AUTH-16: Internal-page actions and browser authority (P2)

Internal pages have opaque origins and no page scripting; privileged actions
require the current trusted internal document plus valid user activation/input
delay, never merely an action URL.

**Boundary and attacker input.** Forged about URLs/forms, web-page requests,
stale back-navigation clicks and synthetic input cross browser-settings and
credential-management boundaries.

**Enforcement.** `docState.channelOK`, `ipageSubmit`, `channelInputOK`,
`guardOK`, internal-document creation and navigation scheme policy. Paths:
`engine/internalchannel.go`, `engine/policy.go`,
`engine/internalpages_passwords.go`, `engine/doc.go`.

**Regression evidence.** `./engine`:
`TestInternalPageHasNoScriptsAndOpaqueOrigin`, `TestInternalChannelSecurity`,
`TestWebPageCannotDrivePasswordsPage`, `TestSec3BackClickInternalActions`.

**Limitations.** Trusted automation/embedder interfaces can intentionally act
with greater authority and have separate contracts. These tests cover
representative settings, history and password actions; each newly added
internal action needs explicit routing and identity validation.

## Review result

Two new regression tests strengthen credential-mode cache separation and
same-URL document replacement. The existing nested-srcdoc SameSite probe now
requires a same-site control to send both cookies and both cross-site requests
to arrive without either cookie, preventing a vacuous pass when cookies are
dropped or requests never run. No production change was needed for these paths.
Remaining work includes broader lifecycle interleavings, actual platform
file/device behavior, and keeping this evidence aligned as new APIs and state
stores are added. This review did not re-audit native code, parsers,
cryptographic primitives or every Web API.
