# T164 · Procurement and owner review

Agent 2, 31 December 2026. Base 73fe327355b9f579bb089bcdc82a52f0f2ff12a1.
Checked merged #181, #204, #207, #229 and #232, the accounting roadmap,
contract v1, Agent A and B evidence and release notes. Only #75 was open
at claim. Its payment design is separate and remains untouched.

## Scope and controls

Own only isolated calculations in internal/financeops, a local review tool,
tests and this evidence. No production schema, permission, route or
replication change. Current GET /api/v1/accounts/summary and /journal under
the same prefix require report view. GET /api/v1/stock, GET /api/v1/stock/{id}/moves
and POST /api/v1/stock/{id}/move require stock management. stock_items has
an entered cost and REAL on_hand. stock_moves stores quantity and balance,
not immutable unit costs. Current POS recipe consumption and purchase
expenses stay authoritative. Never derive historical cost from today's price.

Reuse ReviewOrder, Open/Shadow.Apply, PeriodCharge, PayrollControl, Variance,
and report helpers. Existing tests include TestOrderHistory, TestWeightedAverage,
TestConservation and TestAnalyticalControls. No calls to SaveJournal. Hotel.books
is canonical. ProjectAccountingV1 preflight does not authorize AP or stock
posting. Before integration Agent 1 and the accountant must agree account
and department mappings, reversal identities, freshness, policy versions
and cutoff. Test replay, concurrent duplicate sources, failed allocations,
foreign scopes, dates, arithmetic boundaries and cancellation with fixtures.
