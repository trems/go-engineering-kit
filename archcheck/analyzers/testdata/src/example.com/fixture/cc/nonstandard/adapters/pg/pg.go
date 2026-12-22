package pg

import "example.com/fixture/cc/nonstandard/pkg/core"

var _ = core.ID("literal") // want `\[ARCH002\] crossconv: constant conversion to core\.ID manufactures a domain value without validation; call core\.ParseID\(\.\.\.\) instead`

func rawToID(raw string) core.ID {
	return core.ID(raw) // want `\[ARCH002\] crossconv: conversion from string to protected type core\.ID bypasses its constructor; call core\.ParseID\(\.\.\.\) instead`
}
