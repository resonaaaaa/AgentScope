package eino

import "errors"

var (
	ErrMissingRun            = errors.New("eino: missing run")
	ErrMissingInvocationKey  = errors.New("eino: missing model invocation key")
	ErrUnsupportedOption     = errors.New("eino: unsupported model option")
	ErrUnsupportedMessage    = errors.New("eino: unsupported message")
	ErrConversion            = errors.New("eino: conversion failed")
	ErrUnsupportedContent    = errors.New("eino: unsupported content")
	ErrUnsupportedToolCall   = errors.New("eino: unsupported tool call")
	ErrUnsupportedToolSchema = errors.New("eino: unsupported tool schema")
	ErrInvalidJSON           = errors.New("eino: invalid JSON")
	ErrInvalidMetadata       = errors.New("eino: invalid response metadata")
	ErrMissingModel          = errors.New("eino: missing model")
	ErrUnsupportedStream     = errors.New("eino: streaming adapter not implemented")
)
