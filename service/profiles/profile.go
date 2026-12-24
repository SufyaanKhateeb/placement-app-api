// Package profiles contains the self-authored portion of a user's identity.
package profiles

import (
	"bytes"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

const maxReadmeBytes = 32 * 1024

type project struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Pinned      bool   `json:"pinned"`
}
type link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// Only self-authored fields belong here. Contact, academic and application
// records must never be joined to this projection.
type showcase struct {
	DisplayName string    `json:"displayName"`
	Headline    string    `json:"headline"`
	Skills      []string  `json:"skills"`
	Projects    []project `json:"projects"`
	Links       []link    `json:"links"`
}
type document struct {
	showcase
	Readme string `json:"readme"`
}
type projection struct {
	showcase
	HTML string `json:"html"`
}

func validLink(raw string) bool {
	if len(raw) > 2048 || strings.ContainsAny(raw, "\\ \t\n\r") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

func (doc *document) prepare() (projection, error) {
	doc.DisplayName = strings.TrimSpace(doc.DisplayName)
	doc.Headline = strings.TrimSpace(doc.Headline)
	if doc.DisplayName == "" || utf8.RuneCountInString(doc.DisplayName) > 100 || utf8.RuneCountInString(doc.Headline) > 160 {
		return projection{}, errors.New("enter a display name of up to 100 characters and a headline of up to 160 characters")
	}
	if len(doc.Skills) > 20 || len(doc.Projects) > 6 || len(doc.Links) > 6 {
		return projection{}, errors.New("include up to 20 skills, 6 projects and 6 links")
	}
	for i, skill := range doc.Skills {
		skill = strings.TrimSpace(skill)
		if skill == "" || utf8.RuneCountInString(skill) > 48 {
			return projection{}, errors.New("each skill needs a name of up to 48 characters")
		}
		doc.Skills[i] = skill
	}
	for i := range doc.Projects {
		p := &doc.Projects[i]
		p.Name, p.Description, p.URL = strings.TrimSpace(p.Name), strings.TrimSpace(p.Description), strings.TrimSpace(p.URL)
		if p.Name == "" || utf8.RuneCountInString(p.Name) > 100 || utf8.RuneCountInString(p.Description) > 360 {
			return projection{}, errors.New("each project needs a name of up to 100 characters and a description of up to 360 characters")
		}
		if p.URL != "" && !validLink(p.URL) {
			return projection{}, errors.New("use HTTPS for project links")
		}
	}
	for i := range doc.Links {
		l := &doc.Links[i]
		l.Label, l.URL = strings.TrimSpace(l.Label), strings.TrimSpace(l.URL)
		if l.Label == "" || utf8.RuneCountInString(l.Label) > 48 || !validLink(l.URL) {
			return projection{}, errors.New("each link needs a label of up to 48 characters and an HTTPS address")
		}
	}
	if doc.Skills == nil {
		doc.Skills = []string{}
	}
	if doc.Projects == nil {
		doc.Projects = []project{}
	}
	if doc.Links == nil {
		doc.Links = []link{}
	}
	html, err := render(doc.Readme)
	return projection{doc.showcase, html}, err
}

var markdown = goldmark.New()

// Inspect the same parsed document we render, including reference links and
// autolinks. Do not enable raw HTML, arbitrary attributes or remote images.
func render(source string) (string, error) {
	if len(source) > maxReadmeBytes || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return "", errors.New("use a UTF-8 README of at most 32 KiB")
	}
	data := []byte(source)
	root := markdown.Parser().Parse(text.NewReader(data))
	err := ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		var href []byte
		switch n := node.(type) {
		case *ast.RawHTML, *ast.HTMLBlock, *ast.Image:
			return ast.WalkStop, errors.New("remove HTML and embedded images from your README")
		case *ast.Link:
			href = n.Destination
		case *ast.AutoLink:
			href = n.URL(data)
		default:
			return ast.WalkContinue, nil
		}
		if !validLink(string(href)) {
			return ast.WalkStop, errors.New("use absolute HTTPS links in your README")
		}
		return ast.WalkContinue, nil
	})
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := markdown.Renderer().Render(&out, data, root); err != nil {
		return "", errors.New("could not render README")
	}
	return out.String(), nil
}
