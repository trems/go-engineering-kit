package service

import (
	"time"

	"example.com/fixture/domain"
	"example.com/thirdparty/thing"
)

type Raw string

type LocalID = domain.TaskID

func conversions(raw string, taskID domain.TaskID, n int) []any {
	return []any{
		string(taskID),           // want `\[ARCH002\] crossconv: conversion from protected type domain\.TaskID to string strips the domain type`
		domain.TaskID(raw),       // want `\[ARCH002\] crossconv: conversion from string to protected type domain\.TaskID bypasses its constructor; call domain\.ParseTaskID\(\.\.\.\) instead`
		domain.TaskID("literal"), // want `\[ARCH002\] crossconv: constant conversion to domain\.TaskID manufactures a domain value without validation; call domain\.ParseTaskID\(\.\.\.\) instead`
		domain.SessionID(taskID), // want `\[ARCH002\] crossconv: conversion from domain\.TaskID to domain\.SessionID bypasses validation on domain\.SessionID`
		domain.Quantity(3),       // want `\[ARCH002\] crossconv: constant conversion to domain\.Quantity manufactures a domain value without validation`
		domain.TaskID(n),         // want `\[ARCH002\] crossconv: conversion from int to protected type domain\.TaskID bypasses its constructor`
		domain.TaskID(Raw(raw)),  // want `\[ARCH002\] crossconv: conversion from service\.Raw to protected type domain\.TaskID bypasses its constructor`
		LocalID(raw),             // want `\[ARCH002\] crossconv: conversion from string to protected type domain\.TaskID bypasses its constructor`
		domain.RawAlias(raw),     // want `\[ARCH002\] crossconv: conversion from string to protected type domain\.TaskID bypasses its constructor`
		domain.TaskID(taskID),    // same-type non-constant conversion: no diagnostic
		domain.IgnoredID(raw),    // crossconv.ignore_types
		thing.ID(raw),            // external non-protected named basic type
		string([]byte(raw)),
		time.Duration(n),
		int64(n),
		Raw(raw),
	}
}
