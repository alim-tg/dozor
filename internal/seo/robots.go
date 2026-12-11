package seo

import (
	"regexp"
	"strings"
)

type rule struct {
	allow   bool
	pattern string
	re      *regexp.Regexp
}

type group struct {
	agents []string
	rules  []rule
}

type Robots struct {
	groups   []group
	Sitemaps []string
}

func ParseRobots(text string) *Robots {
	r := &Robots{}
	var cur *group
	lastWasAgent := false
	for _, line := range strings.Split(text, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "user-agent":
			if cur == nil || !lastWasAgent {
				r.groups = append(r.groups, group{})
				cur = &r.groups[len(r.groups)-1]
			}
			cur.agents = append(cur.agents, strings.ToLower(v))
			lastWasAgent = true
		case "allow", "disallow":
			lastWasAgent = false
			if cur == nil {
				continue
			}
			if v == "" {
				continue
			}
			cur.rules = append(cur.rules, rule{allow: k == "allow", pattern: v, re: compile(v)})
		case "sitemap":
			lastWasAgent = false
			if v != "" {
				r.Sitemaps = append(r.Sitemaps, v)
			}
		default:
			lastWasAgent = false
		}
	}
	return r
}

func compile(p string) *regexp.Regexp {
	anchored := strings.HasSuffix(p, "$")
	p = strings.TrimSuffix(p, "$")
	var b strings.Builder
	b.WriteString("^")
	for _, part := range strings.Split(p, "*") {
		b.WriteString(regexp.QuoteMeta(part))
		b.WriteString(".*")
	}
	s := strings.TrimSuffix(b.String(), ".*")
	if anchored {
		s += "$"
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return regexp.MustCompile("^$")
	}
	return re
}

func (r *Robots) groupFor(agent string) *group {
	agent = strings.ToLower(agent)
	var star *group
	best, bestLen := -1, 0
	for i := range r.groups {
		for _, a := range r.groups[i].agents {
			if a == "*" {
				star = &r.groups[i]
				continue
			}
			if strings.Contains(agent, a) && len(a) > bestLen {
				best, bestLen = i, len(a)
			}
		}
	}
	if best >= 0 {
		return &r.groups[best]
	}
	return star
}

func (r *Robots) Allowed(agent, path string) bool {
	g := r.groupFor(agent)
	if g == nil {
		return true
	}
	if path == "" {
		path = "/"
	}
	allowed, length := true, -1
	for _, ru := range g.rules {
		if ru.re.MatchString(path) {
			l := len(ru.pattern)
			if l > length || (l == length && ru.allow) {
				allowed, length = ru.allow, l
			}
		}
	}
	return allowed
}

func (r *Robots) BlocksAll(agent string) bool {
	return !r.Allowed(agent, "/") && !r.Allowed(agent, "/index.html")
}
