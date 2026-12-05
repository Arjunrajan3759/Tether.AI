package discovery

import "context"

// A new provider needs only its own implementation and init registration.
type testExtensionProvider struct{}

func (*testExtensionProvider) Name() string { return "test-extension" }
func (*testExtensionProvider) Discover(ctx context.Context) ([]Model, error) {
	if err := ctx.Err(); err != nil {
		return []Model{}, err
	}
	return []Model{{ID: "test-extension/echo", Name: "echo", Provider: "test-extension"}}, nil
}
func init() { _ = Register(&testExtensionProvider{}) }
