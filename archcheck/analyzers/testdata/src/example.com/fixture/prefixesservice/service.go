package prefixesservice

import "example.com/fixture/domain"

var _ = domain.MustThing{}  // want `\[ARCH001\] ctorbypass: composite literal of domain\.MustThing bypasses constructor domain\.MustMustThing`
var _ = &domain.MustThing{} // want `\[ARCH001\] ctorbypass: composite literal of domain\.MustThing bypasses constructor domain\.MustMustThing`
