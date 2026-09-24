package router

import (
	"net/http"
	"regexp"
	"sort"
	"strings"

	"dev.ograh/internal/config"
)

// Route is a compiled route ready for matching.
type Route struct {
	Name        string
	Priority    int
	Upstream    string
	StripPrefix string
	PathPattern pathPattern
	Methods     map[string]struct{}
	Headers     []headerMatcher
	Query       []queryMatcher
	Specificity int
	Index       int // original order for stable sort
	Plugins     []config.PluginConfig
}

type pathPattern struct {
	kind     pathKind
	raw      string
	prefix   string
	segments []segment
}

type pathKind int

const (
	pathExact pathKind = iota
	pathPrefix
	pathParam
)

type segment struct {
	literal string
	param   string // non-empty if param
}

type headerMatcher struct {
	name  string
	exact string
	re    *regexp.Regexp
}

type queryMatcher struct {
	key   string
	exact string
	re    *regexp.Regexp
}

// Router holds compiled routes sorted by specificity then priority.
type Router struct {
	routes []*Route
}

func Compile(cfgs []config.RouteConfig) (*Router, error) {
	routes := make([]*Route, 0, len(cfgs))
	for i, c := range cfgs {
		r, err := compileRoute(c, i)
		if err != nil {
			return nil, err
		}
		routes = append(routes, r)
	}
	sort.SliceStable(routes, func(i, j int) bool {
		if routes[i].Specificity != routes[j].Specificity {
			return routes[i].Specificity > routes[j].Specificity
		}
		if routes[i].Priority != routes[j].Priority {
			return routes[i].Priority > routes[j].Priority
		}
		return routes[i].Index < routes[j].Index
	})
	return &Router{routes: routes}, nil
}

func compileRoute(c config.RouteConfig, index int) (*Route, error) {
	pp, spec, err := compilePath(c.Match.Path)
	if err != nil {
		return nil, err
	}
	r := &Route{
		Name:        c.Name,
		Priority:    c.Priority,
		Upstream:    c.Upstream,
		StripPrefix: c.StripPrefix,
		PathPattern: pp,
		Specificity: spec,
		Index:       index,
		Plugins:     c.Plugins,
	}
	if len(c.Match.Methods) > 0 {
		r.Methods = make(map[string]struct{}, len(c.Match.Methods))
		for _, m := range c.Match.Methods {
			r.Methods[strings.ToUpper(m)] = struct{}{}
		}
		r.Specificity += 10
	}
	for name, val := range c.Match.Headers {
		hm := headerMatcher{name: http.CanonicalHeaderKey(name)}
		if strings.HasPrefix(val, "/") && strings.HasSuffix(val, "/") && len(val) > 2 {
			re, err := regexp.Compile(val[1 : len(val)-1])
			if err != nil {
				return nil, err
			}
			hm.re = re
		} else {
			hm.exact = val
		}
		r.Headers = append(r.Headers, hm)
		r.Specificity += 5
	}
	for key, val := range c.Match.Query {
		qm := queryMatcher{key: key}
		if strings.HasPrefix(val, "/") && strings.HasSuffix(val, "/") && len(val) > 2 {
			re, err := regexp.Compile(val[1 : len(val)-1])
			if err != nil {
				return nil, err
			}
			qm.re = re
		} else {
			qm.exact = val
		}
		r.Query = append(r.Query, qm)
		r.Specificity += 3
	}
	return r, nil
}

func compilePath(path string) (pathPattern, int, error) {
	if path == "" {
		path = "/"
	}
	pp := pathPattern{raw: path}
	if strings.Contains(path, "{") {
		pp.kind = pathParam
		parts := strings.Split(strings.Trim(path, "/"), "/")
		for _, p := range parts {
			if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
				pp.segments = append(pp.segments, segment{param: p[1 : len(p)-1]})
			} else {
				pp.segments = append(pp.segments, segment{literal: p})
			}
		}
		return pp, 50 + len(pp.segments)*2, nil
	}
	if strings.HasSuffix(path, "/*") {
		pp.kind = pathPrefix
		pp.prefix = strings.TrimSuffix(path, "/*")
		if pp.prefix == "" {
			pp.prefix = "/"
		}
		return pp, 20 + len(pp.prefix), nil
	}
	pp.kind = pathExact
	return pp, 100 + len(path), nil
}

// Match returns the first matching route, or nil.
func (rt *Router) Match(r *http.Request) *Route {
	for _, route := range rt.routes {
		if route.matches(r) {
			return route
		}
	}
	return nil
}

func (route *Route) matches(r *http.Request) bool {
	if route.Methods != nil {
		if _, ok := route.Methods[r.Method]; !ok {
			return false
		}
	}
	if !route.PathPattern.match(r.URL.Path) {
		return false
	}
	for _, hm := range route.Headers {
		val := r.Header.Get(hm.name)
		if hm.re != nil {
			if !hm.re.MatchString(val) {
				return false
			}
		} else if val != hm.exact {
			return false
		}
	}
	q := r.URL.Query()
	for _, qm := range route.Query {
		val := q.Get(qm.key)
		if qm.re != nil {
			if !qm.re.MatchString(val) {
				return false
			}
		} else if val != qm.exact {
			return false
		}
	}
	return true
}

func (p pathPattern) match(path string) bool {
	switch p.kind {
	case pathExact:
		return path == p.raw
	case pathPrefix:
		if p.prefix == "/" {
			return true
		}
		return path == p.prefix || strings.HasPrefix(path, p.prefix+"/")
	case pathParam:
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if path == "/" {
			parts = nil
		}
		if len(parts) != len(p.segments) {
			return false
		}
		for i, seg := range p.segments {
			if seg.param != "" {
				if parts[i] == "" {
					return false
				}
				continue
			}
			if parts[i] != seg.literal {
				return false
			}
		}
		return true
	}
	return false
}

func (rt *Router) Routes() []*Route { return rt.routes }
