package severityctoraudit

import "example.com/fixture/domain"

var _ = domain.Task{} // want `\[ARCH001\] \[audit\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
