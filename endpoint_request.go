package envoy_mcp_openapi_processor

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

type paramError struct {
	paramIn   string
	paramName string
	reason    string
}

type endpointRequest struct {
	path         string
	pathParams   map[string]string
	queryParams  url.Values
	extraHeaders map[string]string
}

func newEndpointRequest(endpoint endpoint, arguments map[string]any) (*endpointRequest, *paramError) {
	extraHeaders := map[string]string{
		// Overwrite the accept header from mcp client to support response content-types other than application/json
		"accept": "*/*",
	}
	if endpoint.ContentType != "" {
		extraHeaders["content-type"] = endpoint.ContentType
	}

	r := &endpointRequest{
		pathParams:   make(map[string]string),
		queryParams:  url.Values{},
		extraHeaders: extraHeaders,
	}

	for paramName, paramConfig := range endpoint.Parameters {
		paramMap, ok := paramConfig.(map[string]any)
		if !ok {
			continue
		}

		paramIn, _ := paramMap["in"].(string)
		required, _ := paramMap["required"].(bool)
		value, exists := arguments[paramName]
		if !exists && required {
			return nil, &paramError{paramIn: paramIn, paramName: paramName, reason: "required but missing"}
		}
		if !exists {
			continue
		}

		if err := r.applyEndpointArgument(paramIn, paramName, value); err != nil {
			return nil, err
		}
	}

	path, err := renderEndpointPath(endpoint, r.pathParams)
	if err != nil {
		return nil, err
	}
	r.path = path

	return r, nil
}

// renderEndpointPath expands the template defined in path_template.go.
// It encodes each value within its segment. It rejects dot segments and paths
// that match a concrete path in the spec. OpenAPI gives concrete paths priority
// over templated paths. The checks also treat %2F and %5C in the expanded path
// as separators; they do not model general upstream URL normalization or
// repeated decoding.
func renderEndpointPath(e endpoint, values map[string]string) (string, *paramError) {
	path, names, err := e.PathTemplate.expand(values)
	if err != nil {
		return "", &paramError{paramIn: openapi3.ParameterInPath, paramName: strings.Join(names, ", "), reason: err.Error()}
	}
	if e.PathTemplate.hasParameters() {
		_, isLiteral := e.LiteralPaths[normalizePath(path)]
		_, isDecodedLiteral := e.LiteralPaths[normalizePath(decodeSeparators(path))]
		if isLiteral || isDecodedLiteral {
			return "", &paramError{paramIn: openapi3.ParameterInPath, paramName: strings.Join(slices.Sorted(maps.Keys(values)), ", "), reason: "must not expand to a path of another operation"}
		}
	}
	return path, nil
}

func (r *endpointRequest) fullPath() string {
	if len(r.queryParams) > 0 {
		return fmt.Sprintf("%s?%s", r.path, r.queryParams.Encode())
	}
	return r.path
}

func jsonScalarToString(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	default:
		return "", false
	}
}

func scalarParamString(paramIn string, paramName string, value any) (string, *paramError) {
	str, ok := jsonScalarToString(value)
	if !ok {
		return "", &paramError{paramIn: paramIn, paramName: paramName, reason: "must be a scalar value"}
	}
	return str, nil
}

func queryParamValues(paramName string, value any) ([]string, *paramError) {
	if slice, ok := value.([]any); ok {
		values := make([]string, 0, len(slice))
		for _, elem := range slice {
			str, ok := jsonScalarToString(elem)
			if !ok {
				return nil, &paramError{paramIn: openapi3.ParameterInQuery, paramName: paramName, reason: "array elements must be scalar values"}
			}
			values = append(values, str)
		}
		return values, nil
	}

	str, ok := jsonScalarToString(value)
	if !ok {
		return nil, &paramError{paramIn: openapi3.ParameterInQuery, paramName: paramName, reason: "must be a scalar value or array of scalars"}
	}
	return []string{str}, nil
}

func (r *endpointRequest) applyEndpointArgument(paramIn string, paramName string, value any) *paramError {
	switch paramIn {
	case openapi3.ParameterInPath:
		str, err := scalarParamString(paramIn, paramName, value)
		if err != nil {
			return err
		}
		r.pathParams[paramName] = str
	case openapi3.ParameterInQuery:
		values, err := queryParamValues(paramName, value)
		if err != nil {
			return err
		}
		for _, queryValue := range values {
			r.queryParams.Add(paramName, queryValue)
		}
	case openapi3.ParameterInHeader:
		str, err := scalarParamString(paramIn, paramName, value)
		if err != nil {
			return err
		}
		r.extraHeaders[paramName] = str
	}
	return nil
}

func marshalRequestBody(endpoint endpoint, arguments map[string]any) ([]byte, error) {
	if !endpoint.supportsBody() {
		return []byte{}, nil
	}
	bodyValue, exists := arguments["body"]
	if !exists {
		return []byte{}, nil
	}
	return json.Marshal(bodyValue)
}
