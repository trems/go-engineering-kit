package helpers // want `^\[ARCH004\] domainboundary \(unlisted-package\): .*example\.com/fixture/layout/helpers.*Every package must belong to a declared layer\.`

// Unlisted package with zero imports.
func Helper() int { return 1 }
