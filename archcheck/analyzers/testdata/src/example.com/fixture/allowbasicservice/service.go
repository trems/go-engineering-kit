package allowbasicservice

import "example.com/fixture/domain"

type Raw string

func conversions(raw string, taskID domain.TaskID) []any {
	return []any{
		string(taskID),           // allowed by crossconv.allow_to_basic: true
		domain.TaskID(raw),       // want `\[ARCH002\] crossconv: conversion from string to protected type domain\.TaskID bypasses its constructor`
		domain.SessionID(taskID), // want `\[ARCH002\] crossconv: conversion from domain\.TaskID to domain\.SessionID bypasses validation`
		domain.Quantity(3),       // want `\[ARCH002\] crossconv: constant conversion to domain\.Quantity manufactures a domain value without validation`
		domain.TaskID("literal"), // want `\[ARCH002\] crossconv: constant conversion to domain\.TaskID manufactures a domain value without validation`
		Raw(taskID),              // want `\[ARCH002\] crossconv: conversion from protected type domain\.TaskID to allowbasicservice\.Raw strips the domain type`
	}
}
