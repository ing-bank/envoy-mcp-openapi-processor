package envoy_mcp_openapi_processor

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Path templating follows the OpenAPI Specification 3.2.0, section 4.8.2
// "Path Templating" (https://spec.openapis.org/oas/v3.2.0.html#path-templating):
//
//	path-template       = "/" *( path-segment "/" ) [ path-segment ]
//	path-segment        = 1*( path-literal / template-expression )
//	path-literal        = 1*pchar
//	template-expression = "{" template-expression-param-name "}"
//
// Path parameter values must not add unescaped "/", "?" or "#" to the URL.
// The default RFC 6570 simple style percent-encodes every byte outside the
// unreserved set. Each value stays in its path segment.

// parsedPathTemplate is a path template accepted by parsePathTemplate, the
// only place that should construct one.
type parsedPathTemplate struct {
	raw      string
	segments [][]parsedPathPart
}

// parsedPathPart is a literal, or a template expression if parameter is set.
// Parameter names are never empty, so parameter == "" means literal.
type parsedPathPart struct {
	literal   string
	parameter string
}

func parsePathTemplate(path string) (*parsedPathTemplate, error) {
	rest, ok := strings.CutPrefix(path, "/")
	if !ok {
		return nil, errors.New("path must begin with /")
	}

	rawSegments := strings.Split(rest, "/")
	parsed := &parsedPathTemplate{raw: path}
	for i, rawSegment := range rawSegments {
		// An empty final segment represents a trailing slash; empty interior
		// segments are invalid.
		if rawSegment == "" && i != len(rawSegments)-1 {
			return nil, errors.New("path contains an empty segment")
		}
		segment, err := parsePathTemplateSegment(rawSegment)
		if err != nil {
			return nil, err
		}
		parsed.segments = append(parsed.segments, segment)
	}
	return parsed, nil
}

// parsePathTemplateSegment splits a segment into literals and expressions. A
// stray "}" is rejected by isPathLiteral, since it is not a pchar.
func parsePathTemplateSegment(segment string) ([]parsedPathPart, error) {
	var parts []parsedPathPart
	for segment != "" {
		// Validate the literal prefix, then parse the next template expression.
		literalPrefix, expressionAndSuffix, hasExpression := strings.Cut(segment, "{")
		if !isPathLiteral(literalPrefix) {
			return nil, errors.New("path contains a character that is not allowed in a URL path, or a malformed percent escape")
		}
		if decoded, _ := url.PathUnescape(literalPrefix); containsControl(decoded) {
			return nil, errors.New("path contains an encoded control character")
		}
		if literalPrefix != "" {
			parts = append(parts, parsedPathPart{literal: literalPrefix})
		}
		if !hasExpression {
			break
		}
		name, rest, closed := strings.Cut(expressionAndSuffix, "}")
		if !closed || name == "" || strings.Contains(name, "{") {
			return nil, errors.New("path contains an invalid template expression")
		}
		parts = append(parts, parsedPathPart{parameter: name})
		segment = rest
	}
	return parts, nil
}

// RFC 3986 pchar = unreserved / pct-encoded / sub-delims / ":" / "@".
var pathLiteral = regexp.MustCompile(`^(?:[A-Za-z0-9._~!$&'()*+,;=:@-]|%[0-9A-Fa-f]{2})*$`)

func isPathLiteral(s string) bool {
	return pathLiteral.MatchString(s)
}

// String returns the template as written in the OpenAPI document.
func (p *parsedPathTemplate) String() string {
	return p.raw
}

func (p *parsedPathTemplate) hasParameters() bool {
	return len(p.parameterNames()) > 0
}

// parameterNames returns the path parameters in template order.
func (p *parsedPathTemplate) parameterNames() []string {
	var names []string
	for _, segment := range p.segments {
		for _, part := range segment {
			if part.parameter != "" {
				names = append(names, part.parameter)
			}
		}
	}
	return names
}

// containsControl reports whether s contains a Unicode control character.
// Upstreams that decode paths can mishandle encoded control characters. NUL
// truncates C strings. CR and LF split log lines and headers.
func containsControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

func (p *parsedPathTemplate) expand(values map[string]string) (path string, invalidParameterNames []string, err error) {
	var out strings.Builder
	out.WriteByte('/')
	for i, segment := range p.segments {
		if i > 0 {
			out.WriteByte('/')
		}
		var expanded strings.Builder
		var names []string
		for _, part := range segment {
			if part.parameter == "" {
				expanded.WriteString(part.literal)
				continue
			}
			value, ok := values[part.parameter]
			if !ok {
				return "", []string{part.parameter}, errMissingPathParameter
			}
			if containsControl(value) {
				return "", []string{part.parameter}, errControlCharacter
			}
			expanded.WriteString(encodePathParameter(value))
			names = append(names, part.parameter)
		}
		if len(names) > 0 && slices.ContainsFunc(strings.Split(decodeSeparators(expanded.String()), "/"), isEmptyOrDotSegment) {
			return "", names, errDotSegment
		}
		out.WriteString(expanded.String())
	}
	return out.String(), nil, nil
}

var (
	errMissingPathParameter = errors.New("path parameter is missing or not declared")
	errDotSegment           = errors.New("must not expand to an empty, \".\" or \"..\" path segment")
	errControlCharacter     = errors.New("must not contain control characters")
)

// encodePathParameter uses the standard library's percent-encoder, which
// encodes UTF-8 bytes and leaves only unreserved characters unescaped. Query
// escaping uses '+' for spaces, so convert those to the URI form '%20'.
func encodePathParameter(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

// decodeSeparators turns %2F and %5C into "/". RFC 3986 says they are not
// separators, but common proxies and frameworks decode them before routing.
func decodeSeparators(path string) string {
	return strings.NewReplacer("%2F", "/", "%2f", "/", "%5C", "/", "%5c", "/").Replace(path)
}

func isEmptyOrDotSegment(segment string) bool {
	switch normalizePath(segment) {
	case "", ".", "..":
		return true
	}
	return false
}

// normalizePath decodes escapes of unreserved bytes and uppercases the rest
// (RFC 3986 section 6.2.2). Reserved escapes must remain encoded.
var percentEscape = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

func normalizePath(path string) string {
	return percentEscape.ReplaceAllStringFunc(path, func(escape string) string {
		decoded, _ := url.PathUnescape(escape) // matched escapes are valid
		if unreserved := url.QueryEscape(decoded); len(unreserved) == 1 && unreserved != "+" {
			return decoded
		}
		return strings.ToUpper(escape)
	})
}
