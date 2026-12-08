package main

import (
	"reflect"
	"testing"
)

func TestParseAlbumListQueryValues(t *testing.T) {
	scenarios := []struct {
		name     string
		rawQuery string
		want     albumListQuery
	}{
		{name: "empty", rawQuery: "", want: albumListQuery{}},
		{name: "unrelated parameter", rawQuery: "sort=title", want: albumListQuery{}},
		{name: "zero offset", rawQuery: "offset=0", want: albumListQuery{includeMetadata: true}},
		{
			name:     "all parameters",
			rawQuery: "artist=Miles+Davis&limit=2&offset=4",
			want:     albumListQuery{albumPage: albumPage{artist: "Miles Davis", limit: 2, offset: 4}, includeMetadata: true},
		},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			got, err := parseAlbumListQuery(scenario.rawQuery)
			if err != nil {
				t.Fatalf("parseAlbumListQuery(%q) returned error: %v", scenario.rawQuery, err)
			}
			got.values = nil // Raw values are only retained for link building.
			if !reflect.DeepEqual(got, scenario.want) {
				t.Fatalf("parseAlbumListQuery(%q) = %+v, want %+v", scenario.rawQuery, got, scenario.want)
			}
		})
	}
}

func TestParseAlbumListQueryReportsFirstInvalidParameter(t *testing.T) {
	scenarios := []struct {
		rawQuery string
		want     string
	}{
		{rawQuery: "limit=x&offset=1&offset=2", want: "limit must be a positive integer"},
		{rawQuery: "offset=-1&artist=a&artist=b", want: "offset must be a non-negative integer"},
		{rawQuery: "limit=1&artist=a&artist=b", want: "artist must be specified once"},
	}
	for _, scenario := range scenarios {
		_, err := parseAlbumListQuery(scenario.rawQuery)
		if err == nil || err.Error() != scenario.want {
			t.Errorf("parseAlbumListQuery(%q) error = %v, want %q", scenario.rawQuery, err, scenario.want)
		}
	}
}
