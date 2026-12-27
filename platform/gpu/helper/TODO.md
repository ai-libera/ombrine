# platform/gpu/helper TODO

- Move onto the shared platform/helper (GPU + media helper roles, agreed with mediahelper):
  register the "gpu" role, keep IsHelperInvocation/Main as thin wrappers for cmd/browser.
  (2026-12-25) Done (stale): helper_linux.go already registers the "gpu" role on
  platform/helper and wraps IsInvocation/RunIfHelper.
