//go:build !ignore

package taggeddb

import _ "net/http" // want `\[ARCH004\] domainboundary \(domain-no-infra\): package example\.com/fixture/domain/taggeddb must not import "net/http"`
