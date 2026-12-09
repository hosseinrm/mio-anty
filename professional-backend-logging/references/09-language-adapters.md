## LANGUAGE-SPECIFIC IMPLEMENTATION

Adapt implementation to the actual language and framework.

## Go Projects

Preferred default:

- Standard library log/slog (Go 1.21+), if compatible with the existing stack.
- JSONHandler for production.
- Context-aware logging.
- Request-scoped context.
- Dependency injection where appropriate.
- HTTP middleware.
- Wrap errors with fmt.Errorf and %w where appropriate; inspect chains with errors.Is and errors.As.
- Graceful shutdown logging.
- OpenTelemetry integration when justified.

Do not introduce Zap or Zerolog unless there is an existing convention or a measurable technical reason.

Avoid unnecessary global mutable logger state.

Do not disable CGO or change runtime architecture for logging purposes.

Use appropriate logger abstractions without creating excessive abstraction layers.

## Other Languages

Select mature, actively maintained logging libraries appropriate to the language and framework.

Follow the same schema, security, performance, and architectural rules.

## Adapter task
Verify actual runtime/library version and supported APIs. In Go, slog context methods do not automatically serialize context values; attach safe correlation attributes explicitly or via a tested handler. Preserve handler WithAttrs/WithGroup, concurrency and Enabled semantics when extending handlers. Use existing mature loggers in other languages; consult local dependency docs or official versioned docs when needed. Do not force a new abstraction or rewrite a good implementation. Adapt these principles to framework-native facilities and explain meaningful tradeoffs.
