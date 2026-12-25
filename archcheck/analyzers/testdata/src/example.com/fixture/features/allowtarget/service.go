package allowtarget

import (
	"example.com/fixture/domain"
	"example.com/fixture/dto"
	gendto "example.com/fixture/gen/dto"
	"example.com/fixture/pb"
	"example.com/thirdparty/thing"
)

func conversions(raw string, taskID domain.TaskID) []any {
	return []any{
		dto.ID(taskID),           // allowed: target package matches **/dto/**
		gendto.ID(taskID),        // allowed: target package matches **/gen/**
		pb.ID(taskID),            // allowed: target package matches **/pb/**
		thing.ID(taskID),         // want `\[ARCH002\] crossconv: conversion from protected type domain\.TaskID to thing\.ID strips the domain type`
		domain.SessionID(taskID), // want `\[ARCH002\] crossconv: conversion from domain\.TaskID to domain\.SessionID bypasses validation on domain\.SessionID`
		domain.TaskID(raw),       // want `\[ARCH002\] crossconv: conversion from string to protected type domain\.TaskID bypasses its constructor`
		dto.ID(raw),              // no protected domain type involved
	}
}
