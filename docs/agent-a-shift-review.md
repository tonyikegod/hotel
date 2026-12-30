# A4 · cashier handover review

Base d5e559cf422499a41f92d4891c428f5e5986bdc5. Review independently after the contract. Only Shift, GetShift, the handover heading in the shared staff template and its test change. No route, replication, permission, payment writer or schema change. Coordinate the heading with the shell owner.

Scenario 42 · TestShiftDetailAfterClose uses a frozen clock. A ₦500 payment is counted at close. A ₦100 payment recorded afterwards in that same second appears in the timestamp-based list. Before this change the test failed with two detail rows against saved cash of 50000 kobo and no warning. With the check the saved amounts stay fixed and the detail is flagged. A correct list has no warning. TestShiftCloseOut and TestAppFilesAreVersionedAndSmall also passed locally.

Reproduce with go test -run 'TestShiftDetailAfterClose|TestShiftCloseOut|TestAppFilesAreVersionedAndSmall' ./internal/hotel ./internal/staffapi

This detects a mismatch only. Offsetting changes can preserve totals. A warning cannot establish which payment belonged. Never move a payment or change the close on this evidence alone. Authoritative membership still requires agreement with the payment writer and schema owners on atomic assignment for both order and folio receipts, replication, offline restore and unknown historical membership. Browser, concurrent-close and staging evidence pending. Roll back by reverting this change. No stored data changes.
