package config

import (
	"fmt"
	"net/url"
	"strings"
)

func (c *Config) Validate() error {
	if c.Server.Listen == "" {
		return fmt.Errorf("server.listen is required")
	}
	if c.Admin.Listen == "" {
		return fmt.Errorf("admin.listen is required")
	}

	upstreams := make(map[string]struct{}, len(c.Upstreams))
	for i, u := range c.Upstreams {
		if u.Name == "" {
			return fmt.Errorf("upstreams[%d].name is required", i)
		}
		if _, ok := upstreams[u.Name]; ok {
			return fmt.Errorf("duplicate upstream name %q", u.Name)
		}
		upstreams[u.Name] = struct{}{}

		strategy := u.Strategy
		if strategy == "" {
			strategy = "round_robin"
			c.Upstreams[i].Strategy = strategy
		}
		switch strategy {
		case "round_robin", "weighted", "least_conn":
		default:
			return fmt.Errorf("upstream %q: unknown strategy %q", u.Name, strategy)
		}
		if len(u.Backends) == 0 {
			return fmt.Errorf("upstream %q: at least one backend required", u.Name)
		}
		for j, b := range u.Backends {
			if b.URL == "" {
				return fmt.Errorf("upstream %q backends[%d].url is required", u.Name, j)
			}
			parsed, err := url.Parse(b.URL)
			if err != nil || parsed.Scheme == "" || parsed.Host == "" {
				return fmt.Errorf("upstream %q backends[%d].url is invalid: %s", u.Name, j, b.URL)
			}
			if strategy == "weighted" && b.Weight <= 0 {
				c.Upstreams[i].Backends[j].Weight = 1
			}
		}
		applyHealthDefaults(&c.Upstreams[i].Health)
		applyProxyDefaults(&c.Upstreams[i].Proxy)
	}

	names := make(map[string]struct{}, len(c.Routes))
	for i, r := range c.Routes {
		if r.Name == "" {
			return fmt.Errorf("routes[%d].name is required", i)
		}
		if _, ok := names[r.Name]; ok {
			return fmt.Errorf("duplicate route name %q", r.Name)
		}
		names[r.Name] = struct{}{}
		if r.Match.Path == "" {
			return fmt.Errorf("route %q: match.path is required", r.Name)
		}
		if r.Upstream == "" {
			return fmt.Errorf("route %q: upstream is required", r.Name)
		}
		if _, ok := upstreams[r.Upstream]; !ok {
			return fmt.Errorf("route %q: unknown upstream %q", r.Name, r.Upstream)
		}
		for j, m := range r.Match.Methods {
			c.Routes[i].Match.Methods[j] = strings.ToUpper(m)
		}
		for _, p := range r.Plugins {
			if p.Name == "" {
				return fmt.Errorf("route %q: plugin name is required", r.Name)
			}
		}
	}
	for _, p := range c.Plugins {
		if p.Name == "" {
			return fmt.Errorf("global plugin name is required")
		}
	}
	return nil
}

func applyHealthDefaults(h *HealthConfig) {
	if h.Path == "" {
		h.Path = "/healthz"
	}
	if h.Interval == 0 {
		h.Interval = Duration(5e9) // 5s
	}
	if h.Timeout == 0 {
		h.Timeout = Duration(2e9)
	}
	if h.HealthyThreshold == 0 {
		h.HealthyThreshold = 2
	}
	if h.UnhealthyThreshold == 0 {
		h.UnhealthyThreshold = 3
	}
	if h.PassiveEjectAfter == 0 {
		h.PassiveEjectAfter = 3
	}
	if h.PassiveEjectFor == 0 {
		h.PassiveEjectFor = Duration(30e9)
	}
}

func applyProxyDefaults(p *ProxyConfig) {
	if p.Timeout == 0 {
		p.Timeout = Duration(30e9)
	}
	if p.MaxIdleConnsPerHost == 0 {
		p.MaxIdleConnsPerHost = 100
	}
	if p.IdleConnTimeout == 0 {
		p.IdleConnTimeout = Duration(90e9)
	}
}
