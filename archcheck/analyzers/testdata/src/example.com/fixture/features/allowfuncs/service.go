package allowfuncs

import "example.com/fixture/domain"

type Repo struct{}

type ValueRepo struct{}

func ToDomain() *domain.Task {
	return &domain.Task{}
}

func RestoreTask() domain.Task {
	return domain.Task{}
}

func WithClosure() {
	func() {
		_ = domain.Task{}
	}()
}

func (r *Repo) Load() *domain.Task {
	return &domain.Task{}
}

func (r ValueRepo) Load() *domain.Task {
	return &domain.Task{} // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
}

func (r *Repo) ToDomain() *domain.Task {
	return &domain.Task{}
}

func Bad() {
	_ = domain.Task{} // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
}

func closureFactory() func() {
	return func() {
		_ = domain.Task{} // want `\[ARCH001\] ctorbypass: composite literal of domain\.Task bypasses constructor domain\.NewTask; call domain\.NewTask\(\.\.\.\) instead`
	}
}
