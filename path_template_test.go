package envoy_mcp_openapi_processor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustParsePathTemplate(t testing.TB, path string) *parsedPathTemplate {
	t.Helper()
	template, err := parsePathTemplate(path)
	require.NoError(t, err, path)
	return template
}

func TestParsePathTemplate(t *testing.T) {
	t.Parallel()

	for _, path := range []string{
		"/", "/users", "/users/", "/users/{id}", "/users/{id}/photos", "/files/{name}.{ext}",
		"/v{version}/x", "/{a}{b}", "/a%20b/{id}", "/x/a:b@c;d=e,f+g!$&'()*", "/{name with spaces}",
	} {
		_, err := parsePathTemplate(path)
		assert.NoError(t, err, path)
	}

	for _, path := range []string{
		"", "users", "//users", "/users//{id}", "/users/{id", "/users/id}", "/users/{}", "/users/{a{b}}",
		"/users/%{id}", "/users/%zz", "/users/%", "/users/a b", "/users/café", "/users?x=1", "/users#x", `/a\b`,
		"/users/%00", "/users/a%0Ab", "/users/a%1fb", "/users/a%7F", "/users/a%C2%85b",
	} {
		_, err := parsePathTemplate(path)
		assert.Error(t, err, path)
	}
}

func TestParsePathTemplateParameterNames(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"folder", "ext", "version"}, mustParsePathTemplate(t, "/files/{folder}.{ext}/v{version}").parameterNames())
	assert.Empty(t, mustParsePathTemplate(t, "/files/a%7Bb%7D").parameterNames())
}

func TestNormalizePath(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"/users/alice":     "/users/alice",
		"/users/%61lice":   "/users/alice",
		"/users/%2e%2E":    "/users/..",
		"/users/a%2fb":     "/users/a%2Fb",
		"/users/caf%c3%a9": "/users/caf%C3%A9",
		"/users/%25":       "/users/%25",
		"/users/%20%2b%3a": "/users/%20%2B%3A",
		"/users/%7e%41":    "/users/~A",
		"/users/%zz%":      "/users/%zz%",
	} {
		assert.Equal(t, want, normalizePath(in), in)
	}
}
