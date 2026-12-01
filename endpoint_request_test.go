package envoy_mcp_openapi_processor

import (
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewEndpointRequest_BuildsRequestFromArguments(t *testing.T) {
	endpoint := endpoint{
		Method:       "post",
		PathTemplate: mustParsePathTemplate(t, "/users/{id}"),
		ContentType:  "application/json",
		Parameters: map[string]any{
			"id": map[string]any{
				"in":       openapi3.ParameterInPath,
				"required": true,
			},
			"status": map[string]any{
				"in": openapi3.ParameterInQuery,
			},
			"role": map[string]any{
				"in": openapi3.ParameterInQuery,
			},
			"x-trace-id": map[string]any{
				"in": openapi3.ParameterInHeader,
			},
		},
	}

	request, err := newEndpointRequest(endpoint, map[string]any{
		"id":         "123",
		"role":       []any{"admin", "editor"},
		"status":     "active",
		"x-trace-id": "trace-1",
	})

	require.Nil(t, err)
	require.NotNil(t, request)
	assert.Equal(t, "/users/123?role=admin&role=editor&status=active", request.fullPath())
	assert.Equal(t, "*/*", request.extraHeaders["accept"])
	assert.Equal(t, "application/json", request.extraHeaders["content-type"])
	assert.Equal(t, "trace-1", request.extraHeaders["x-trace-id"])
}

func TestNewEndpointRequest_ReturnsErrorForMissingRequiredArgument(t *testing.T) {
	endpoint := endpoint{
		PathTemplate: mustParsePathTemplate(t, "/users/{id}"),
		Parameters: map[string]any{
			"id": map[string]any{
				"in":       openapi3.ParameterInPath,
				"required": true,
			},
		},
	}

	request, err := newEndpointRequest(endpoint, map[string]any{})

	assert.Nil(t, request)
	require.NotNil(t, err)
	assert.Equal(t, openapi3.ParameterInPath, err.paramIn)
	assert.Equal(t, "id", err.paramName)
	assert.Equal(t, "required but missing", err.reason)
}

func TestNewEndpointRequest_ReturnsErrorForNestedJSONHeaderArgument(t *testing.T) {
	endpoint := endpoint{
		PathTemplate: mustParsePathTemplate(t, "/users"),
		Parameters: map[string]any{
			"x-metadata": map[string]any{
				"in": openapi3.ParameterInHeader,
			},
		},
	}

	request, err := newEndpointRequest(endpoint, map[string]any{
		"x-metadata": map[string]any{
			"nested": map[string]any{
				"property": "test",
			},
		},
	})

	assert.Nil(t, request)
	require.NotNil(t, err)
	assert.Equal(t, openapi3.ParameterInHeader, err.paramIn)
	assert.Equal(t, "x-metadata", err.paramName)
	assert.Equal(t, "must be a scalar value", err.reason)
}

func TestNewEndpointRequest_EncodesPathValuesWithSimpleStyle(t *testing.T) {
	t.Parallel()

	endpoint := endpoint{
		PathTemplate: mustParsePathTemplate(t, "/users/{id}/photos"),
		Parameters: map[string]any{
			"id": map[string]any{"in": openapi3.ParameterInPath, "required": true},
		},
	}

	for _, tc := range []struct {
		value any
		path  string
	}{
		{"alice", "/users/alice/photos"},
		{"abc-._~", "/users/abc-._~/photos"},
		{"a b", "/users/a%20b/photos"},
		{"café", "/users/caf%C3%A9/photos"},
		{"a&b=c", "/users/a%26b%3Dc/photos"},
		{"a:b@c+d", "/users/a%3Ab%40c%2Bd/photos"},
		{"a b~%/?:#", "/users/a%20b~%25%2F%3F%3A%23/photos"},
		{`1\extra`, "/users/1%5Cextra/photos"},
		{"1#fragment", "/users/1%23fragment/photos"},
		{"...", "/users/.../photos"},
		{true, "/users/true/photos"},
		{float64(1234567), "/users/1234567/photos"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			request, err := newEndpointRequest(endpoint, map[string]any{"id": tc.value})
			require.Nil(t, err)
			assert.Equal(t, tc.path, request.fullPath())
		})
	}
}

func TestNewEndpointRequest_RejectsEmptyAndDotSegments(t *testing.T) {
	t.Parallel()

	params := map[string]any{
		"a": map[string]any{"in": openapi3.ParameterInPath, "required": true},
		"b": map[string]any{"in": openapi3.ParameterInPath, "required": true},
	}
	for _, tc := range []struct {
		template string
		a, b     string
		invalid  string
	}{
		{"/users/{a}/x/{b}", ".", "b", "a"},
		{"/users/{a}{b}", ".", ".", "a, b"},
		{"/users/{a}{b}", "", "", "a, b"},
		{"/users/.{a}/{b}", ".", "b", "a"},
		{"/users/%2E{a}/{b}", "", "b", "a"},
		// An upstream that decodes %2F or %5C would see dot or empty segments.
		{"/users/{a}/x/{b}", `..\admin`, "b", "a"},
		{"/users/{a}/x/{b}", "1//2", "b", "a"},
	} {
		t.Run(tc.template+" "+tc.a+" "+tc.b, func(t *testing.T) {
			request, err := newEndpointRequest(endpoint{PathTemplate: mustParsePathTemplate(t, tc.template), Parameters: params}, map[string]any{"a": tc.a, "b": tc.b})
			assert.Nil(t, request)
			require.NotNil(t, err)
			assert.Equal(t, tc.invalid, err.paramName)
			assert.Equal(t, errDotSegment.Error(), err.reason)
		})
	}
}

func TestNewEndpointRequest_AllowsDotsWithinSegment(t *testing.T) {
	t.Parallel()

	params := map[string]any{
		"a": map[string]any{"in": openapi3.ParameterInPath, "required": true},
		"b": map[string]any{"in": openapi3.ParameterInPath, "required": true},
	}
	request, err := newEndpointRequest(endpoint{PathTemplate: mustParsePathTemplate(t, "/files/{a}.{b}"), Parameters: params}, map[string]any{"a": "..", "b": ""})
	require.Nil(t, err)
	assert.Equal(t, "/files/...", request.fullPath())
}

func TestNewEndpointRequest_RejectsControlCharacters(t *testing.T) {
	t.Parallel()

	endpoint := endpoint{
		PathTemplate: mustParsePathTemplate(t, "/users/{id}.json"),
		Parameters:   map[string]any{"id": map[string]any{"in": openapi3.ParameterInPath, "required": true}},
	}
	for _, value := range []string{"admin\x00", "\x00", "a\tb", "a\r\nb", "a\x1fb", "a\x7fb", "a\u0085b"} {
		request, err := newEndpointRequest(endpoint, map[string]any{"id": value})
		assert.Nil(t, request, "%q", value)
		require.NotNil(t, err, "%q", value)
		assert.Equal(t, "id", err.paramName)
		assert.Equal(t, "must not contain control characters", err.reason)
	}
}

func TestNewEndpointRequest_RejectsPathOfAnotherOperation(t *testing.T) {
	t.Parallel()

	endpoint := endpoint{
		PathTemplate: mustParsePathTemplate(t, "/pets/{petId}"),
		Parameters:   map[string]any{"petId": map[string]any{"in": openapi3.ParameterInPath, "required": true}},
		LiteralPaths: map[string]struct{}{"/pets/mine": {}, "/pets/a/b": {}},
	}

	// An upstream that decodes %2F routes /pets/a%2Fb to /pets/a/b.
	for _, value := range []string{"mine", "a/b", `a\b`} {
		request, err := newEndpointRequest(endpoint, map[string]any{"petId": value})
		assert.Nil(t, request, value)
		require.NotNil(t, err, value)
		assert.Equal(t, "petId", err.paramName)
	}

	request, err := newEndpointRequest(endpoint, map[string]any{"petId": "mine2"})
	require.Nil(t, err)
	assert.Equal(t, "/pets/mine2", request.fullPath())
}

func TestNewEndpointRequest_FormatsNumbersWithoutExponent(t *testing.T) {
	t.Parallel()

	request, err := newEndpointRequest(endpoint{
		PathTemplate: mustParsePathTemplate(t, "/pets"),
		Parameters: map[string]any{
			"limit":    map[string]any{"in": openapi3.ParameterInQuery},
			"x-amount": map[string]any{"in": openapi3.ParameterInHeader},
		},
	}, map[string]any{"limit": float64(1234567), "x-amount": float64(1e21)})
	require.Nil(t, err)
	assert.Equal(t, "/pets?limit=1234567", request.fullPath())
	assert.Equal(t, "1000000000000000000000", request.extraHeaders["x-amount"])
}

func TestNewEndpointRequest_RejectsPathParameterDeclaredAsQuery(t *testing.T) {
	t.Parallel()

	request, err := newEndpointRequest(endpoint{
		PathTemplate: mustParsePathTemplate(t, "/users/{id}"),
		Parameters:   map[string]any{"id": map[string]any{"in": openapi3.ParameterInQuery}},
	}, map[string]any{"id": "123"})
	assert.Nil(t, request)
	require.NotNil(t, err)
	assert.Equal(t, "id", err.paramName)
}

func TestNewEndpointRequest_DoesNotResubstitutePathValues(t *testing.T) {
	t.Parallel()

	request, err := newEndpointRequest(endpoint{
		PathTemplate: mustParsePathTemplate(t, "/{first}/{second}"),
		Parameters: map[string]any{
			"first":  map[string]any{"in": openapi3.ParameterInPath, "required": true},
			"second": map[string]any{"in": openapi3.ParameterInPath, "required": true},
		},
	}, map[string]any{"first": "{second}", "second": "value"})

	require.Nil(t, err)
	assert.Equal(t, "/%7Bsecond%7D/value", request.fullPath())
}
