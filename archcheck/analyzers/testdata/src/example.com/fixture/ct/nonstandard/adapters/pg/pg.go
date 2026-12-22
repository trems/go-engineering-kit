package pg

import "example.com/fixture/ct/nonstandard/pkg/core"

var _ = core.Entity{}    // want `\[ARCH001\] ctorbypass: composite literal of core\.Entity bypasses constructor core\.NewEntity; call core\.NewEntity\(\.\.\.\) instead`
var _ = &core.Entity{}   // want `\[ARCH001\] ctorbypass: composite literal of core\.Entity bypasses constructor core\.NewEntity; call core\.NewEntity\(\.\.\.\) instead`
var _ = new(core.Entity) // want `\[ARCH001\] ctorbypass: new\(core\.Entity\) bypasses constructor core\.NewEntity; call core\.NewEntity\(\.\.\.\) instead`
var _ = core.Ignored{}   // ctorbypass.ignore_types
