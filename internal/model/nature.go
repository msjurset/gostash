package model

import (
	"encoding/json"
	"strings"
)

// NatureData is the structured biogeographic, seasonality, safety, and
// morphological profile stored in item.Metadata["nature"] for natural
// specimens (mushrooms, trees, birds, plants, insects, wildlife).
type NatureData struct {
	Category       string            `json:"category,omitempty"`
	ScientificName string            `json:"scientific_name,omitempty"`
	CommonName     string            `json:"common_name,omitempty"`
	Safety         *NatureSafety     `json:"safety,omitempty"`
	Biogeography   *NatureBiogeog    `json:"biogeography,omitempty"`
	Seasonality    *NatureSeason     `json:"seasonality,omitempty"`
	Morphology     *NatureMorphology `json:"morphology,omitempty"`
}

// NatureSafety captures edibility, toxicity, and caution flags for a specimen.
type NatureSafety struct {
	Status        string `json:"status,omitempty"`
	Caution       string `json:"caution,omitempty"`
	EdibilityNote string `json:"edibility_note,omitempty"`
}

// NatureBiogeog captures standardized geographic range and habitat metadata
// suitable for rendering interactive range maps and species filters.
type NatureBiogeog struct {
	Regions    []string `json:"regions,omitempty"`
	Ecoregions []string `json:"ecoregions,omitempty"`
	ElevationM []int    `json:"elevation_m,omitempty"`
	Habitat    []string `json:"habitat,omitempty"`
}

// NatureSeason captures 12-month activity intensities (0=absent, 1=low,
// 2=moderate, 3=peak, indexed Jan..Dec) for animated heatmap scrubbers.
type NatureSeason struct {
	ActivityType    string           `json:"activity_type,omitempty"`
	NorthMonths     []int            `json:"north_months,omitempty"`
	SouthMonths     []int            `json:"south_months,omitempty"`
	RegionalSeasons map[string][]int `json:"regional_seasons,omitempty"`
	RegionalNotes   string           `json:"regional_notes,omitempty"`
}

// NatureMorphology captures structured field-guide traits, key visual features,
// and look-alike species for morphological safety guides.
type NatureMorphology struct {
	Traits      map[string]string `json:"traits,omitempty"`
	KeyFeatures []string          `json:"key_features,omitempty"`
	Lookalikes  []NatureLookalike `json:"lookalikes,omitempty"`
}

// NatureLookalike describes a commonly confused species and how to tell it apart.
type NatureLookalike struct {
	Name          string `json:"name"`
	Toxicity      string `json:"toxicity,omitempty"`
	Distinguisher string `json:"distinguisher,omitempty"`
}

// HasContent reports whether the NatureData holds meaningful identification data.
func (n *NatureData) HasContent() bool {
	if n == nil {
		return false
	}
	if strings.TrimSpace(n.Category) != "" ||
		strings.TrimSpace(n.ScientificName) != "" ||
		strings.TrimSpace(n.CommonName) != "" {
		return true
	}
	if n.Biogeography != nil && (len(n.Biogeography.Regions) > 0 || len(n.Biogeography.Ecoregions) > 0) {
		return true
	}
	if n.Morphology != nil && (len(n.Morphology.KeyFeatures) > 0 || len(n.Morphology.Lookalikes) > 0) {
		return true
	}
	return false
}

// Nature returns the structured NatureData stored in item.Metadata["nature"], if present.
func (item *Item) Nature() *NatureData {
	if item == nil || len(item.Metadata) == 0 {
		return nil
	}
	var wrapper struct {
		Nature *NatureData `json:"nature"`
	}
	if err := json.Unmarshal(item.Metadata, &wrapper); err != nil || wrapper.Nature == nil {
		return nil
	}
	if !wrapper.Nature.HasContent() {
		return nil
	}
	return wrapper.Nature
}
