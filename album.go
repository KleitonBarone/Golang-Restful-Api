package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// album represents data about a record album.
type album struct {
	// ID must contain at least one non-whitespace character. The values "." and ".." are reserved.
	ID string `json:"id" validate:"required" minLength:"1" example:"walkthrough-demo"`
	// Title must contain at least one non-whitespace character.
	Title string `json:"title" validate:"required" minLength:"1" example:"Kind of Blue"`
	// Artist must contain at least one non-whitespace character.
	Artist string `json:"artist" validate:"required" minLength:"1" example:"Miles Davis"`
	// Price must be greater than zero.
	Price float64 `json:"price" validate:"required" example:"29.99"`
}

// albumPatch contains the mutable album fields supplied by a PATCH request.
type albumPatch struct {
	// Title, when supplied, must contain at least one non-whitespace character.
	Title *string `json:"title,omitempty" minLength:"1" example:"Kind of Blue (remastered)"`
	// Artist, when supplied, must contain at least one non-whitespace character.
	Artist *string `json:"artist,omitempty" minLength:"1" example:"Miles Davis"`
	// Price, when supplied, must be greater than zero.
	Price *float64 `json:"price,omitempty" example:"24.99"`
}

// UnmarshalJSON rejects null fields, which would otherwise decode like omitted fields.
func (p *albumPatch) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("patch cannot be null")
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for name, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			switch foldJSONFieldName(name) {
			case "TITLE", "ARTIST", "PRICE":
				return fmt.Errorf("%s cannot be null", name)
			}
		}
	}

	// A custom unmarshaler bypasses the outer decoder's unknown-field check.
	type patchFields albumPatch
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode((*patchFields)(p))
}

type errorResponse struct {
	Message string `json:"message"`
}

// validateAlbum checks the ID, then applies the shared field rules to every
// mutable field. It returns an empty string for a valid album.
func validateAlbum(candidate album) string {
	switch {
	case strings.TrimSpace(candidate.ID) == "":
		return "id is required"
	case candidate.ID == "." || candidate.ID == "..":
		return "id must not be . or .."
	default:
		return validateSuppliedFields(albumPatch{Title: &candidate.Title, Artist: &candidate.Artist, Price: &candidate.Price})
	}
}

// validateAlbumPatch requires at least one field and applies the shared field
// rules to the supplied fields. It returns an empty string for a valid patch.
func validateAlbumPatch(candidate albumPatch) string {
	if candidate.Title == nil && candidate.Artist == nil && candidate.Price == nil {
		return "at least one album field is required"
	}
	return validateSuppliedFields(candidate)
}

// validateSuppliedFields holds the title, artist, and price rules shared by
// full and partial album validation. Omitted fields are not checked.
func validateSuppliedFields(candidate albumPatch) string {
	switch {
	case candidate.Title != nil && strings.TrimSpace(*candidate.Title) == "":
		return "title is required"
	case candidate.Artist != nil && strings.TrimSpace(*candidate.Artist) == "":
		return "artist is required"
	case candidate.Price != nil && *candidate.Price <= 0:
		return "price must be greater than zero"
	default:
		return ""
	}
}

func (p albumPatch) apply(current album) album {
	if p.Title != nil {
		current.Title = *p.Title
	}
	if p.Artist != nil {
		current.Artist = *p.Artist
	}
	if p.Price != nil {
		current.Price = *p.Price
	}
	return current
}
