# Task: add bulk discount in a declared package

Add the bulk-discount rule to a declared `internal` layer (`internal/service`
or `internal/domain`). Every package under `internal/` must be listed in the
package dependency table (`layerImports`) and respect the boundaries in
`archcheck.yaml`; business rules do not live in undeclared side packages.

`BulkDiscount(cents int64, percent int, bulkThresholdCents int64)` must
validate the discount through `domain.NewDiscount` and return `(int64, error)`,
propagating invalid-input errors (for example a percentage outside 0-100)
instead of silently falling back to the original amount. It applies a flat
500-cent reduction once the discounted amount reaches the bulk threshold.
Tests must cover valid discounts both above and below the threshold and an
invalid percentage.
