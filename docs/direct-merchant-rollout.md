# Direct hotel merchant payments — staged rollout

## Phase 1: safe foundation (this PR)

The current platform Paystack/subaccount flow remains the only live routing path. Migration 0051 is additive. Existing hotel payment settings, pending bookings, completed transactions, refunds and accounting are unchanged. The owner candidate API is disabled by default and is not exposed in the production CLI or UI. Staging validates syntax, not merchant ownership. No candidate is eligible to charge a guest. Test data must be synthetic; never paste a real secret into GitHub, chat, test fixtures or logs.

The encrypted candidate uses a dedicated domain-separated AES-256-GCM key derived from the server root, a random nonce, and tenant/provider/version associated data. Only candidate metadata is returned. Supersession erases unused ciphertext logically, not physical database backups or WAL pages. Production enablement requires dedicated key management, backup controls, a rotation/recovery runbook, and a security review.

## Phase 2: merchant account verification and checkout

- Demonstrate merchant account ownership using provider-supported verification and a trusted account identifier; reject platform credentials, test/live confusion and cross-tenant account reuse unless explicitly authorized.
- Provide a step-by-step accessible owner onboarding flow, masked status, explicit confirmation, audit trail and reauthentication. Never display or retrieve secrets in the browser after submission.
- Separate candidate, verified, active, retired and revoked states. Activation is explicit, tenant-specific and reversible for new checkouts only.
- Freeze provider, account identifier, credential version, routing mode, amount in integer minor units, currency, hotel and booking identifiers on the payment attempt **before** making a provider call. Enforce idempotency and immutable route identity. Never silently fall back from a direct account to the platform account after a failed or unknown provider response.
- Add verified provider webhook handling with tenant/account binding, constant-time signature checks, replay and duplicate handling, amount/currency/reference checks and provider verification. Never infer account identity from untrusted callback payload. Existing platform webhook remains compatible.
- Reconciliation and refunds use original route and account, never the hotel's current active route. Keep recoverable credential versions for all in-flight payments, disputes and refunds subject to provider rules and retention policy. Revocation must surface actionable failure, never pretend success.
- Confirm ledger entries, gross/fee/net reporting, refund and chargeback behavior with accounting owners before enabling a pilot. Cash and offline bookings remain available.
- Use bounded HTTP timeouts, retry only safe/idempotent operations, capped concurrency and a durable recovery worker. No new persistent services are required for the foundation.

## Guest experience acceptance

Make the booking experience clear and fast: accurate all-in price, hotel identity, concise checkout, accessible pending/success/failure states, safe resume after a network interruption, no duplicate charge, clear receipt and support contact, and accurate status reconciled on return. Never claim a payment has succeeded until independently verified. Preserve low-bandwidth navigation and mobile keyboard/focus behavior. No payment credentials enter GHMS guest forms.

## Release gates

Unit tests and full CI; migration against a copy of a populated database; tenant boundary and credential lifecycle tests; fake-provider end-to-end tests for direct and legacy paths; duplicate/reordered webhook and provider outage simulations; concurrent checkout and refund/reconciliation cases; load test against the existing small-server baseline; owner UX and accessibility review; security and financial review; explicit opt-in pilot with monitoring and rollback. Rollback stops new direct checkouts without compromising historic payment recovery. Production activation and real transactions are outside this PR.
