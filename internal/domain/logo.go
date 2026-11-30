package domain

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

const (
	// MaxLogo is the most bytes a logo has.
	MaxLogo      = 48 << 10
	svgElement   = "svg"
	svgNamespace = "http://www.w3.org/2000/svg"
)

// Logo is an SVG image that is only ever an image: it runs nothing and loads nothing.
type Logo struct{ svg string }

// String is the image's text.
func (l Logo) String() string { return l.svg }

// NewLogoFromValue reads an SVG document, refusing what a logo has no use for.
func NewLogoFromValue(text string) (Logo, error) {
	if len(text) > MaxLogo {
		return Logo{}, fmt.Errorf("the logo is %d bytes, more than %d", len(text), MaxLogo)
	}
	decoder := xml.NewDecoder(strings.NewReader(text))
	rooted := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Logo{}, fmt.Errorf("the logo is not an SVG file: %w", err)
		}
		if err := checkLogoToken(token, rooted); err != nil {
			return Logo{}, err
		}
		if _, ok := token.(xml.StartElement); ok {
			rooted = true
		}
	}
	if !rooted {
		return Logo{}, errors.New("the logo is not an SVG file: it is empty")
	}
	return Logo{text}, nil
}

func checkLogoToken(token xml.Token, rooted bool) error {
	switch token := token.(type) {
	case xml.StartElement:
		if !rooted && (token.Name.Local != svgElement || token.Name.Space != svgNamespace) {
			return fmt.Errorf("the logo is not an SVG file: it starts with <%s>", token.Name.Local)
		}
		return checkLogoElement(token)
	case xml.Directive:
		// A DOCTYPE is an editor's habit; declarations in it are not.
		if bytes.ContainsRune(token, '[') {
			return errors.New("the logo declares entities, and may not")
		}
	case xml.ProcInst:
		if token.Target != "xml" {
			return fmt.Errorf("the logo has a <?%s?>, and may not", token.Target)
		}
	}
	return nil
}

func checkLogoElement(element xml.StartElement) error {
	banned := []string{"script", "foreignobject", "handler", "listener"}
	if slices.Contains(banned, strings.ToLower(element.Name.Local)) {
		return fmt.Errorf("the logo has a <%s>, and may not", element.Name.Local)
	}
	for _, attribute := range element.Attr {
		name := strings.ToLower(attribute.Name.Local)
		if strings.HasPrefix(name, "on") {
			return fmt.Errorf("the logo runs something (%s), and may not", attribute.Name.Local)
		}
		value := strings.TrimSpace(attribute.Value)
		if name == "href" && !strings.HasPrefix(value, "#") && !strings.HasPrefix(value, "data:image/") {
			return errors.New("the logo links to something outside itself, and may not")
		}
	}
	return nil
}
