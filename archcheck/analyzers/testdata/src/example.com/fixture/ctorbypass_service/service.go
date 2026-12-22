package service

import (
	"time"

	"example.com/fixture/domain"
	"example.com/thirdparty/thing"
)

type LocalTask = domain.Task

var (
	_ = domain.Task{}                      // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
	_ = &domain.Task{}                     // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
	_ = new(domain.Task)                   // want `\[ARCH001\] ctorbypass: new\(domain\.Task\) bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
	_ = domain.Item{}                      // want `\[ARCH001\] ctorbypass: composite literal of domain\.Item bypasses constructor domain\.NewItem; call domain\.NewItem\(\.\.\.\) instead`
	_ = &domain.Item{}                     // want `\[ARCH001\] ctorbypass: composite literal of domain\.Item bypasses constructor domain\.NewItem; call domain\.NewItem\(\.\.\.\) instead`
	_ = domain.Box[int]{}                  // want `\[ARCH001\] ctorbypass: composite literal of domain\.Box\[int\] bypasses constructor domain\.NewBox; call domain\.NewBox\(\.\.\.\) instead`
	_ = &domain.Box[int]{}                 // want `\[ARCH001\] ctorbypass: composite literal of domain\.Box\[int\] bypasses constructor domain\.NewBox; call domain\.NewBox\(\.\.\.\) instead`
	_ = new(domain.Box[int])               // want `\[ARCH001\] ctorbypass: new\(domain\.Box\[int\]\) bypasses constructor domain\.NewBox; call domain\.NewBox\(\.\.\.\) instead`
	_ = domain.Token{}                     // want `\[ARCH001\] ctorbypass: composite literal of domain\.Token bypasses constructor domain\.ParseToken; call domain\.ParseToken\(\.\.\.\) instead`
	_ = domain.Payload{Name: "non-empty"}  // want `\[ARCH001\] ctorbypass: composite literal of domain\.Payload bypasses constructor domain\.NewPayload; call domain\.NewPayload\(\.\.\.\) instead`
	_ = &domain.Payload{Name: "non-empty"} // want `\[ARCH001\] ctorbypass: composite literal of domain\.Payload bypasses constructor domain\.NewPayload; call domain\.NewPayload\(\.\.\.\) instead`
	_ = LocalTask{}                        // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
	_ = domain.TaskAlias{}                 // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
	_ = &domain.TaskAlias{}                // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`

	// Negative cases: not constructor-backed, ignored, external, or var declaration.
	_ = domain.NoCtor{}
	_ = &domain.NoCtor{X: 1}
	_ = domain.Fake{}
	_ = domain.Ignored{}   // ctorbypass.ignore_types
	_ = domain.MustThing{} // prefix Must is not configured in base.yaml
	_ = thing.Thing{}      // external package, not protected_packages
	_ = thing.NewThing("ok")
	_ = time.Time{}
)

var zeroTask domain.Task

func zeroTaskErr(err error) (domain.Task, error) {
	return domain.Task{}, err
}

func zeroTaskPtrErr(err error) (*domain.Task, error) {
	return &domain.Task{}, err
}

func zeroItemErr(err error) (domain.Item, error) {
	return domain.Item{}, err
}

func nonEmptyPayloadErr(err error) (domain.Payload, error) {
	return domain.Payload{Name: "x"}, err // want `\[ARCH001\] ctorbypass: composite literal of domain\.Payload bypasses constructor domain\.NewPayload`
}

func nilErrorReturn() (domain.Task, error) {
	return domain.Task{}, nil // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask`
}
