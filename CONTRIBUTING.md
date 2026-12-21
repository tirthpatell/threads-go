# Contributing to Threads API Go Client

Thank you for contributing! This guide helps you get started with development.

## Prerequisites

- Go 1.21 or later (tested on 1.21 to 1.27)
- Git
- Threads API credentials, only to run the examples (the tests need none)

## Development Setup

```bash
# Fork and clone
git clone https://github.com/tirthpatell/threads-go.git
cd threads-go

# Run tests (the library has no dependencies to install)
go vet ./...
go test -race ./...
```

## Code Guidelines

### Style

Follow standard Go conventions:

- Use `gofmt` and `goimports`
- Document all public APIs with GoDoc comments
- Handle errors explicitly with context
- Keep functions focused and under 50 lines
- Use descriptive names

```go
// Good
func validatePostContent(content *PostContent) error {
    if content.Text == "" {
        return NewValidationError(400, "Text required", "Post text cannot be empty", "text")
    }
    return nil
}
```

### Testing

Write tests for new code:

```go
func TestClient_CreateTextPost(t *testing.T) {
    tests := []struct {
        name    string
        content *TextPostContent
        wantErr bool
    }{
        {"valid post", &TextPostContent{Text: "Hello"}, false},
        {"empty text", &TextPostContent{Text: ""}, true},
    }
    
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            // Test implementation
        })
    }
}
```

## Pull Request Process

### Before Submitting

1. Run tests: `go test ./...`
2. Check formatting: `go fmt ./...`
3. Update documentation for new features
4. Write descriptive commit messages

### Commit Format

```
type(scope): brief description

feat(auth): add token refresh support
fix(posts): handle empty response correctly
docs(readme): update authentication examples
```

### Branch Naming

- `feature/add-location-search`
- `fix/token-refresh-race`
- `docs/update-examples`

## Getting Help

- **Issues**: Bug reports and feature requests

When reporting bugs, include:
- Go version and OS
- Code that reproduces the issue
- Expected vs actual behavior

## Recognition

Contributors are recognized in the [release notes](https://github.com/tirthpatell/threads-go/releases).
