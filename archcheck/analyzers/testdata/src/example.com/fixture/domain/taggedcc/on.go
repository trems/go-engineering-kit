//go:build !ignore

package taggedcc

import "example.com/fixture/domain"

var _ = domain.TaskID("tagged") // want `\[ARCH002\] crossconv: constant conversion to domain\.TaskID manufactures a domain value without validation`
