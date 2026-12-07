package model

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// RecipeData is the normalized structured recipe schema stored in item.Metadata["recipe"].
type RecipeData struct {
	Title        string              `json:"title"`
	Description  string              `json:"description,omitempty"`
	ImageURL     string              `json:"imageUrl,omitempty"`
	Author       string              `json:"author,omitempty"`
	SourceURL    string              `json:"sourceUrl,omitempty"`
	Yield        string              `json:"yield,omitempty"`
	PrepTime     string              `json:"prepTime,omitempty"`
	CookTime     string              `json:"cookTime,omitempty"`
	TotalTime    string              `json:"totalTime,omitempty"`
	Category     string              `json:"category,omitempty"`
	Cuisine      string              `json:"cuisine,omitempty"`
	Ingredients  []RecipeIngredient  `json:"ingredients"`
	Instructions []RecipeInstruction `json:"instructions"`
	Nutrition    map[string]string   `json:"nutrition,omitempty"`
	CookHistory  []RecipeCookEntry   `json:"cookHistory,omitempty"`
}

// RecipeCookEntry records a single completed cooking session for a recipe.
type RecipeCookEntry struct {
	CookedAt string `json:"cookedAt"`
	Rating   int    `json:"rating,omitempty"`
	Note     string `json:"note,omitempty"`
}

// LogCook appends a completed cooking session to the recipe's CookHistory.
func (r *RecipeData) LogCook(cookedAt time.Time, rating int, note string) {
	if r == nil {
		return
	}
	if cookedAt.IsZero() {
		cookedAt = time.Now().UTC()
	}
	if rating < 0 {
		rating = 0
	} else if rating > 5 {
		rating = 5
	}
	r.CookHistory = append(r.CookHistory, RecipeCookEntry{
		CookedAt: cookedAt.UTC().Format(time.RFC3339),
		Rating:   rating,
		Note:     strings.TrimSpace(note),
	})
}

// ParseCookTime parses an entry's CookedAt string into time.Time.
func ParseCookTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// FormatCookStars returns a visual 5-star string for a 1..5 rating.
func FormatCookStars(rating int) string {
	if rating <= 0 {
		return ""
	}
	if rating > 5 {
		rating = 5
	}
	return strings.Repeat("★", rating) + strings.Repeat("☆", 5-rating)
}

// RecipeIngredient is a single ingredient line with an optional sub-section header.
type RecipeIngredient struct {
	Text    string `json:"text"`
	Section string `json:"section,omitempty"`
}

// RecipeInstruction is a numbered cooking step with an optional title and sub-section header.
type RecipeInstruction struct {
	StepNumber int    `json:"stepNumber"`
	Title      string `json:"title,omitempty"`
	Text       string `json:"text"`
	Section    string `json:"section,omitempty"`
}

// HasContent reports whether the recipe has at least one ingredient or instruction.
func (r *RecipeData) HasContent() bool {
	return r != nil && (len(r.Ingredients) > 0 || len(r.Instructions) > 0)
}

var redundantStepTitleRe = regexp.MustCompile(`(?i)^(?:step\s*#?\s*\d+|\d+)[\s:.\-\)*]*$`)

// Normalize ensures step numbers are 1-indexed and non-zero, and strips redundant step titles.
func (r *RecipeData) Normalize() {
	if r == nil {
		return
	}
	if strings.TrimSpace(r.Title) == "" {
		r.Title = "Recipe"
	}
	for i := range r.Instructions {
		if r.Instructions[i].StepNumber <= 0 || (i > 0 && r.Instructions[i].StepNumber == 1) {
			r.Instructions[i].StepNumber = i + 1
		}
		t := strings.TrimSpace(r.Instructions[i].Title)
		if t != "" {
			if redundantStepTitleRe.MatchString(t) ||
				strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Instructions[i].Text)), strings.ToLower(t)) {
				r.Instructions[i].Title = ""
			} else {
				r.Instructions[i].Title = t
			}
		}
	}
}

// Recipe returns the structured RecipeData stored in item.Metadata["recipe"], if present.
func (item *Item) Recipe() *RecipeData {
	if item == nil || len(item.Metadata) == 0 {
		return nil
	}
	var wrapper struct {
		Recipe *RecipeData `json:"recipe"`
	}
	if err := json.Unmarshal(item.Metadata, &wrapper); err != nil || wrapper.Recipe == nil {
		return nil
	}
	wrapper.Recipe.Normalize()
	if !wrapper.Recipe.HasContent() {
		return nil
	}
	return wrapper.Recipe
}

// IsRecipe reports whether the item has structured recipe metadata or is tagged recipe/recipes/cooking/food.
func (item *Item) IsRecipe() bool {
	if item == nil {
		return false
	}
	if item.Recipe() != nil {
		return true
	}
	for _, t := range item.Tags {
		lower := strings.ToLower(t.Name)
		if lower == "recipe" || lower == "recipes" || lower == "cooking" || lower == "food" {
			return true
		}
	}
	return false
}

// ExtractOrLoadRecipe returns the item's stored RecipeData or deterministically extracts
// one from its archived HTML file or extracted/notes text when possible.
func ExtractOrLoadRecipe(item *Item, archivePath string) *RecipeData {
	if item == nil {
		return nil
	}
	if rec := item.Recipe(); rec != nil {
		return rec
	}

	// Try archived HTML file if available
	if archivePath != "" && strings.Contains(strings.ToLower(item.MimeType), "html") {
		if raw, err := os.ReadFile(archivePath); err == nil && len(raw) > 0 {
			if rec := ExtractRecipeFromHTML(string(raw), item.URL, item.Title); rec.HasContent() {
				return rec
			}
		}
	}

	// Try structured Markdown/text in Notes or ExtractedText (snippets, video notes, or recipe-tagged items)
	if rec := ExtractRecipeFromText(item.Notes, item.Title, item.URL); rec.HasContent() {
		return rec
	}
	if rec := ExtractRecipeFromText(item.ExtractedText, item.Title, item.URL); rec.HasContent() {
		return rec
	}
	return nil
}

// --- Deterministic HTML JSON-LD & Text Extractor ---

var scriptLDJSONRe = regexp.MustCompile(`(?is)<script[^>]*type\s*=\s*["']application/ld\+json["'][^>]*>(.*?)</script>`)
var stepPrefixRe = regexp.MustCompile(`(?i)^(?:step\s*\d+[\s:.\-]*|\d+\s*[.\)\-:]\s*|\d+\s+)\s*`)
var isoDurationRe = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// ExtractRecipeFromHTML extracts schema.org/Recipe JSON-LD from raw HTML.
func ExtractRecipeFromHTML(rawHTML, sourceURL, fallbackTitle string) *RecipeData {
	matches := scriptLDJSONRe.FindAllStringSubmatch(rawHTML, -1)
	var candidates []map[string]any
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		block := strings.TrimSpace(m[1])
		if block == "" {
			continue
		}
		var parsed any
		if err := json.Unmarshal([]byte(block), &parsed); err != nil {
			cleaned := strings.Map(func(r rune) rune {
				if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
					return ' '
				}
				return r
			}, block)
			_ = json.Unmarshal([]byte(cleaned), &parsed)
		}
		if parsed != nil {
			collectRecipeObjects(parsed, &candidates)
		}
	}

	for _, obj := range candidates {
		title := jsonString(obj["name"])
		if title == "" {
			title = jsonString(obj["headline"])
		}
		if title == "" {
			title = fallbackTitle
		}
		ings := parseJSONLDIngredients(obj["recipeIngredient"])
		if len(ings) == 0 {
			ings = parseJSONLDIngredients(obj["ingredients"])
		}
		ings = enrichIngredientSections(ings, rawHTML)
		insts := parseJSONLDInstructions(obj["recipeInstructions"])
		if len(ings) > 0 || len(insts) > 0 {
			rec := &RecipeData{
				Title:        title,
				Description:  jsonString(obj["description"]),
				ImageURL:     extractJSONLDImage(obj["image"]),
				Author:       extractJSONLDAuthor(obj["author"]),
				SourceURL:    sourceURL,
				Yield:        extractJSONLDYield(obj["recipeYield"]),
				PrepTime:     formatISODuration(jsonString(obj["prepTime"])),
				CookTime:     formatISODuration(jsonString(obj["cookTime"])),
				TotalTime:    formatISODuration(jsonString(obj["totalTime"])),
				Category:     extractJSONLDList(obj["recipeCategory"]),
				Cuisine:      extractJSONLDList(obj["recipeCuisine"]),
				Ingredients:  ings,
				Instructions: insts,
				Nutrition:    parseJSONLDNutrition(obj["nutrition"]),
			}
			rec.Normalize()
			return rec
		}
	}
	return nil
}

func collectRecipeObjects(node any, out *[]map[string]any) {
	switch v := node.(type) {
	case []any:
		for _, item := range v {
			collectRecipeObjects(item, out)
		}
	case map[string]any:
		if isSchemaRecipeType(v["@type"]) {
			*out = append(*out, v)
		}
		if graph, ok := v["@graph"]; ok {
			collectRecipeObjects(graph, out)
		}
		for k, child := range v {
			if k != "@graph" {
				collectRecipeObjects(child, out)
			}
		}
	}
}

func isSchemaRecipeType(t any) bool {
	switch v := t.(type) {
	case string:
		l := strings.ToLower(strings.TrimSpace(v))
		return l == "recipe" || strings.HasSuffix(l, "/recipe") || strings.HasSuffix(l, ":recipe")
	case []any:
		for _, item := range v {
			if isSchemaRecipeType(item) {
				return true
			}
		}
	}
	return false
}

func decodeCleanText(s string) string {
	if s == "" {
		return ""
	}
	withoutTags := regexp.MustCompile(`<[^>]+>`).ReplaceAllString(s, " ")
	decoded := html.UnescapeString(withoutTags)
	return strings.Join(strings.Fields(decoded), " ")
}

func jsonString(v any) string {
	switch val := v.(type) {
	case string:
		return decodeCleanText(val)
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case []any:
		for _, item := range val {
			if s := jsonString(item); s != "" {
				return s
			}
		}
	case map[string]any:
		for _, k := range []string{"name", "text", "@value", "title"} {
			if s := jsonString(val[k]); s != "" {
				return s
			}
		}
	}
	return ""
}

func extractJSONLDList(v any) string {
	switch val := v.(type) {
	case string:
		return decodeCleanText(val)
	case []any:
		var parts []string
		for _, item := range val {
			if s := jsonString(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	}
	return jsonString(v)
}

func extractJSONLDYield(v any) string {
	switch val := v.(type) {
	case float64:
		return fmt.Sprintf("%.0f servings", val)
	case string:
		return decodeCleanText(val)
	case []any:
		var strs []string
		for _, item := range val {
			if s := jsonString(item); s != "" {
				strs = append(strs, s)
			}
		}
		for _, s := range strs {
			for _, r := range s {
				if unicode.IsLetter(r) {
					return s
				}
			}
		}
		if len(strs) > 0 {
			return strs[0]
		}
	}
	return jsonString(v)
}

func extractJSONLDAuthor(v any) string {
	switch val := v.(type) {
	case string:
		return decodeCleanText(val)
	case []any:
		var names []string
		for _, item := range val {
			if s := extractJSONLDAuthor(item); s != "" {
				names = append(names, s)
			}
		}
		return strings.Join(names, ", ")
	case map[string]any:
		return jsonString(val["name"])
	}
	return ""
}

func extractJSONLDImage(v any) string {
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val)
	case []any:
		for i := len(val) - 1; i >= 0; i-- {
			if u := extractJSONLDImage(val[i]); u != "" {
				return u
			}
		}
	case map[string]any:
		for _, k := range []string{"url", "contentUrl", "@id"} {
			if u := extractJSONLDImage(val[k]); u != "" {
				return u
			}
		}
	}
	return ""
}

func formatISODuration(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(strings.ToUpper(trimmed), "P") {
		return trimmed
	}
	m := isoDurationRe.FindStringSubmatch(strings.ToUpper(trimmed))
	if len(m) == 0 {
		return trimmed
	}
	days, _ := strconv.Atoi(m[1])
	hours, _ := strconv.Atoi(m[2])
	mins, _ := strconv.Atoi(m[3])
	secs, _ := strconv.Atoi(m[4])
	totalHours := days*24 + hours
	var parts []string
	if totalHours > 0 {
		parts = append(parts, fmt.Sprintf("%d hr", totalHours))
	}
	if mins > 0 {
		parts = append(parts, fmt.Sprintf("%d min", mins))
	}
	if len(parts) == 0 && secs > 0 {
		parts = append(parts, fmt.Sprintf("%d sec", secs))
	}
	return strings.Join(parts, " ")
}

func isSectionHeaderLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || len(trimmed) > 65 {
		return false
	}
	if strings.HasSuffix(trimmed, ":") {
		return true
	}
	lower := strings.ToLower(trimmed)
	hasDigit := false
	for _, r := range trimmed {
		if unicode.IsDigit(r) {
			hasDigit = true
			break
		}
	}
	return !hasDigit && (strings.HasPrefix(lower, "for the ") || strings.HasPrefix(lower, "for "))
}

func cleanSectionHeader(line string) string {
	s := strings.TrimSpace(line)
	s = strings.TrimLeft(s, "#*")
	s = strings.TrimRight(s, ":*")
	return strings.TrimSpace(s)
}

func parseJSONLDIngredients(raw any) []RecipeIngredient {
	var list []any
	switch v := raw.(type) {
	case []any:
		list = v
	case nil:
		return nil
	default:
		list = []any{v}
	}
	var out []RecipeIngredient
	var currentSection string
	for _, item := range list {
		text := jsonString(item)
		if text == "" {
			continue
		}
		if isSectionHeaderLine(text) {
			currentSection = cleanSectionHeader(text)
		} else {
			out = append(out, RecipeIngredient{Text: text, Section: currentSection})
		}
	}
	return out
}

// --- DOM Ingredient Section Backfill ---

var (
	wprmContainerOpenRe = regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*wprm-recipe-ingredients-container[^"']*["'][^>]*>`)
	wprmGroupStartRe    = regexp.MustCompile(`(?i)<div[^>]*class=["'][^"']*wprm-recipe-ingredient-group\b[^"']*["'][^>]*>`)
	wprmGroupNameRe     = regexp.MustCompile(`(?is)<(?:h[1-6]|div|p|span)[^>]*class=["'][^"']*wprm-recipe-group-name[^"']*["'][^>]*>(.*?)</(?:h[1-6]|div|p|span)>`)
	wprmIngredientLiRe  = regexp.MustCompile(`(?is)<li[^>]*class=["'][^"']*wprm-recipe-ingredient\b[^"']*["'][^>]*>(.*?)</li>`)
	divTagRe            = regexp.MustCompile(`(?i)<(/?)div\b[^>]*>`)
	domHeadingRe        = regexp.MustCompile(`(?is)<h[2-6][^>]*>(.*?)</h[2-6]>`)
	domPStrongRe        = regexp.MustCompile(`(?is)<p[^>]*>\s*<(?:strong|b)[^>]*>(.*?)</(?:strong|b)>\s*</p>`)
	domLiRe             = regexp.MustCompile(`(?is)<li[^>]*>(.*?)</li>`)
	domContainerOpenRes = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*tasty-recipes?-ingredients-body[^"']*["'][^>]*>`),
		regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*tasty-recipes?-ingredients[^"']*["'][^>]*>`),
		regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*mv-create-ingredients[^"']*["'][^>]*>`),
		regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*ersIngredients[^"']*["'][^>]*>`),
		regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*recipe-ingredients[^"']*["'][^>]*>`),
	}
)

// enrichIngredientSections backfills ingredient section headers from the HTML DOM
// when JSON-LD returned a flat ungrouped ingredient list.
func enrichIngredientSections(ingredients []RecipeIngredient, rawHTML string) []RecipeIngredient {
	if len(ingredients) == 0 || rawHTML == "" {
		return ingredients
	}
	for _, ing := range ingredients {
		if strings.TrimSpace(ing.Section) != "" {
			return ingredients
		}
	}
	domItems := extractDOMIngredientGroups(rawHTML)
	hasSection := false
	for _, item := range domItems {
		if item.Section != "" {
			hasSection = true
			break
		}
	}
	if !hasSection {
		return ingredients
	}
	return applyDOMIngredientSections(ingredients, domItems)
}

func extractDOMIngredientGroups(rawHTML string) []RecipeIngredient {
	if strings.Contains(strings.ToLower(rawHTML), "wprm-recipe-ingredient-group") {
		if items := extractWPRMIngredientGroups(rawHTML); len(items) > 0 {
			return items
		}
	}
	for _, re := range domContainerOpenRes {
		if block := extractBalancedDivBlock(re, rawHTML); block != "" {
			items := extractHeadingGroupedListItems(block)
			for _, it := range items {
				if it.Section != "" {
					return items
				}
			}
		}
	}
	return nil
}

type domTokenKind int

const (
	domTokenGroupStart domTokenKind = iota
	domTokenHeading
	domTokenItem
)

type domTokenEvent struct {
	pos  int
	kind domTokenKind
	text string
}

func extractWPRMIngredientGroups(rawHTML string) []RecipeIngredient {
	slice := extractBalancedDivBlock(wprmContainerOpenRe, rawHTML)
	if slice == "" {
		lower := strings.ToLower(rawHTML)
		idx := strings.Index(lower, "wprm-recipe-ingredient-group")
		if idx < 0 {
			return nil
		}
		start := strings.LastIndex(lower[:idx], "<div")
		if start < 0 {
			start = idx
		}
		tail := rawHTML[start:]
		tailLower := strings.ToLower(tail)
		stop := len(tail)
		for _, marker := range []string{
			"wprm-recipe-instructions-container",
			"wprm-recipe-instruction-group",
			"wprm-recipe-notes-container",
		} {
			if pos := strings.Index(tailLower, marker); pos >= 0 && pos < stop {
				stop = pos
			}
		}
		slice = tail[:stop]
	}

	var events []domTokenEvent
	for _, loc := range wprmGroupStartRe.FindAllStringIndex(slice, -1) {
		events = append(events, domTokenEvent{pos: loc[0], kind: domTokenGroupStart})
	}
	for _, m := range wprmGroupNameRe.FindAllStringSubmatchIndex(slice, -1) {
		if len(m) >= 4 && m[2] >= 0 {
			if name := cleanDOMSectionHeader(slice[m[2]:m[3]]); name != "" {
				events = append(events, domTokenEvent{pos: m[0], kind: domTokenHeading, text: name})
			}
		}
	}
	for _, m := range wprmIngredientLiRe.FindAllStringSubmatchIndex(slice, -1) {
		if len(m) >= 4 && m[2] >= 0 {
			if text := decodeCleanText(slice[m[2]:m[3]]); text != "" {
				events = append(events, domTokenEvent{pos: m[0], kind: domTokenItem, text: text})
			}
		}
	}

	sort.Slice(events, func(i, j int) bool { return events[i].pos < events[j].pos })

	var out []RecipeIngredient
	var currentSection string
	for _, ev := range events {
		switch ev.kind {
		case domTokenGroupStart:
			currentSection = ""
		case domTokenHeading:
			currentSection = ev.text
		case domTokenItem:
			out = append(out, RecipeIngredient{Text: ev.text, Section: currentSection})
		}
	}
	return out
}

func extractHeadingGroupedListItems(containerHTML string) []RecipeIngredient {
	var events []domTokenEvent
	for _, m := range domHeadingRe.FindAllStringSubmatchIndex(containerHTML, -1) {
		if len(m) >= 4 && m[2] >= 0 {
			if name := cleanDOMSectionHeader(containerHTML[m[2]:m[3]]); name != "" {
				events = append(events, domTokenEvent{pos: m[0], kind: domTokenHeading, text: name})
			}
		}
	}
	for _, m := range domPStrongRe.FindAllStringSubmatchIndex(containerHTML, -1) {
		if len(m) >= 4 && m[2] >= 0 {
			if name := cleanDOMSectionHeader(containerHTML[m[2]:m[3]]); name != "" {
				events = append(events, domTokenEvent{pos: m[0], kind: domTokenHeading, text: name})
			}
		}
	}
	for _, m := range domLiRe.FindAllStringSubmatchIndex(containerHTML, -1) {
		if len(m) >= 4 && m[2] >= 0 {
			if text := decodeCleanText(containerHTML[m[2]:m[3]]); text != "" {
				events = append(events, domTokenEvent{pos: m[0], kind: domTokenItem, text: text})
			}
		}
	}

	sort.Slice(events, func(i, j int) bool { return events[i].pos < events[j].pos })

	var out []RecipeIngredient
	var currentSection string
	for _, ev := range events {
		switch ev.kind {
		case domTokenHeading:
			currentSection = ev.text
		case domTokenItem:
			out = append(out, RecipeIngredient{Text: ev.text, Section: currentSection})
		}
	}
	return out
}

func extractBalancedDivBlock(openRe *regexp.Regexp, rawHTML string) string {
	loc := openRe.FindStringIndex(rawHTML)
	if loc == nil {
		return ""
	}
	sub := rawHTML[loc[0]:]
	depth := 0
	for _, m := range divTagRe.FindAllStringSubmatchIndex(sub, -1) {
		isClosing := len(m) >= 4 && m[2] >= 0 && m[3] > m[2]
		if isClosing {
			depth--
		} else {
			depth++
		}
		if depth == 0 {
			return sub[:m[1]]
		}
	}
	return ""
}

func cleanDOMSectionHeader(raw string) string {
	cleaned := decodeCleanText(raw)
	cleaned = strings.Trim(cleaned, ":#* -–—\t")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" || len(cleaned) > 65 {
		return ""
	}
	lower := strings.ToLower(cleaned)
	if lower == "ingredients" || lower == "ingredient" || lower == "shopping list" {
		return ""
	}
	return cleaned
}

func applyDOMIngredientSections(ingredients, domItems []RecipeIngredient) []RecipeIngredient {
	if len(ingredients) == 0 || len(domItems) == 0 {
		return ingredients
	}
	ingWords := make([]map[string]struct{}, len(ingredients))
	for i, ing := range ingredients {
		ingWords[i] = normalizedMatchWords(ing.Text)
	}
	domWords := make([]map[string]struct{}, len(domItems))
	for i, item := range domItems {
		domWords[i] = normalizedMatchWords(item.Text)
	}

	if len(ingredients) == len(domItems) {
		matches := 0
		for i := range ingredients {
			if wordOverlapScore(ingWords[i], domWords[i]) >= 0.4 {
				matches++
			}
		}
		if float64(matches)/float64(len(ingredients)) >= 0.6 {
			out := make([]RecipeIngredient, len(ingredients))
			for i := range ingredients {
				out[i] = RecipeIngredient{Text: ingredients[i].Text, Section: domItems[i].Section}
			}
			return out
		}
	}

	assigned := make([]string, len(ingredients))
	matchedCount := 0
	domCursor := 0
	for i := range ingredients {
		windowEnd := domCursor + 5
		if windowEnd > len(domItems) {
			windowEnd = len(domItems)
		}
		bestIdx := -1
		bestScore := 0.0
		for j := domCursor; j < windowEnd; j++ {
			score := wordOverlapScore(ingWords[i], domWords[j])
			if score > bestScore {
				bestScore = score
				bestIdx = j
			}
		}
		if bestIdx >= 0 && bestScore >= 0.4 {
			assigned[i] = domItems[bestIdx].Section
			matchedCount++
			domCursor = bestIdx + 1
		}
	}

	if float64(matchedCount)/float64(len(ingredients)) < 0.5 {
		return ingredients
	}

	for i := range assigned {
		if assigned[i] == "" && i > 0 && i+1 < len(assigned) && assigned[i-1] != "" && assigned[i-1] == assigned[i+1] {
			assigned[i] = assigned[i-1]
		}
	}

	out := make([]RecipeIngredient, len(ingredients))
	for i := range ingredients {
		out[i] = RecipeIngredient{Text: ingredients[i].Text, Section: assigned[i]}
	}
	return out
}

func normalizedMatchWords(text string) map[string]struct{} {
	words := make(map[string]struct{})
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 2 {
			words[cur.String()] = struct{}{}
		}
		cur.Reset()
	}
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return words
}

func wordOverlapScore(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for w := range a {
		if _, ok := b[w]; ok {
			inter++
		}
	}
	if inter == 0 {
		return 0
	}
	denom := len(a)
	if len(b) < denom {
		denom = len(b)
	}
	return float64(inter) / float64(denom)
}

func parseJSONLDInstructions(raw any) []RecipeInstruction {
	var out []RecipeInstruction
	stepNum := 1

	appendStep := func(text, title, section string) {
		cleaned := strings.TrimSpace(stepPrefixRe.ReplaceAllString(decodeCleanText(text), ""))
		if cleaned == "" {
			return
		}
		cleanTitle := decodeCleanText(title)
		if cleanTitle != "" && (redundantStepTitleRe.MatchString(cleanTitle) ||
			strings.HasPrefix(strings.ToLower(cleaned), strings.ToLower(cleanTitle))) {
			cleanTitle = ""
		}
		out = append(out, RecipeInstruction{
			StepNumber: stepNum,
			Title:      cleanTitle,
			Text:       cleaned,
			Section:    section,
		})
		stepNum++
	}

	var walk func(node any, section string)
	walk = func(node any, section string) {
		switch v := node.(type) {
		case string:
			for _, line := range strings.Split(v, "\n") {
				appendStep(line, "", section)
			}
		case []any:
			for _, item := range v {
				walk(item, section)
			}
		case map[string]any:
			typeStr := strings.ToLower(jsonString(v["@type"]))
			if strings.Contains(typeStr, "howtosection") {
				sec := jsonString(v["name"])
				if sec == "" {
					sec = section
				}
				if v["itemListElement"] != nil {
					walk(v["itemListElement"], sec)
				} else if v["steps"] != nil {
					walk(v["steps"], sec)
				} else {
					walk(v["text"], sec)
				}
				return
			}
			if v["itemListElement"] != nil {
				sec := jsonString(v["name"])
				if sec == "" {
					sec = section
				}
				walk(v["itemListElement"], sec)
				return
			}
			text := jsonString(v["text"])
			if text == "" {
				text = jsonString(v["description"])
			}
			if text == "" {
				text = jsonString(v["name"])
			}
			name := jsonString(v["name"])
			if text != "" {
				title := ""
				if name != text {
					title = name
				}
				appendStep(text, title, section)
			}
		}
	}

	walk(raw, "")
	return out
}

func parseJSONLDNutrition(raw any) map[string]string {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	pairs := [][2]string{
		{"calories", "Calories"},
		{"carbohydrateContent", "Carbs"},
		{"proteinContent", "Protein"},
		{"fatContent", "Fat"},
		{"saturatedFatContent", "Saturated Fat"},
		{"fiberContent", "Fiber"},
		{"sugarContent", "Sugar"},
		{"sodiumContent", "Sodium"},
		{"servingSize", "Serving Size"},
	}
	out := make(map[string]string)
	for _, p := range pairs {
		if val := jsonString(m[p[0]]); val != "" {
			out[p[1]] = val
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

var (
	plainIngHeaderRe         = regexp.MustCompile(`(?i)^(?:#+\s*|\*\*|__)?(?:ingredients(?:\s*(?:\([^)]*\)|for\b[^:]*|-.*))?|what you(?:'ll)? need(?:\s*\([^)]*\))?|shopping list(?:\s*\([^)]*\))?)(?:\*\*|__)?\s*:?\s*$`)
	plainInstHeaderRe        = regexp.MustCompile(`(?i)^(?:#+\s*|\*\*|__)?(?:(?:quick|easy|simple|step-by-step)\s+)?(?:instructions|directions|method|preparation|steps|procedure|how to make(?:\s+[^:]*)?)(?:\s*\([^)]*\))?(?:\*\*|__)?\s*:?\s*$`)
	plainStopHeaderRe        = regexp.MustCompile(`(?i)^(?:#+\s*|\*\*|__)?(?:notes|recipe notes|chef'?s notes|nutrition(?:\s+facts|\s+info(?:rmation)?)?|serving ideas|serving suggestions|ways to serve|to serve|tips(?:\s*(?:and|&|/)\s*variations)?|variations|substitutions|storage|make[- ]ahead|close\s*/\s*call to action|call to action|video|comments|leave a (?:reply|comment)|did you make this)(?:\*\*|__)?\s*:?\s*$`)
	numberedStepLineRe       = regexp.MustCompile(`(?i)^(?:step\s*\d+[\s:.\-)+]+|\d+\s*[.\)\-:]\s+|\d+\s+(?:put|add|stir|mix|whisk|combine|beat|fold|knead|roll|cut|transfer|bake|cook|heat|preheat|melt|saute|sauté|simmer|boil|bring|pour|season|toss|serve|place|arrange|sprinkle|drizzle|garnish|remove|let|cool|chill|refrigerate|freeze|cover|uncover|drain|rinse|peel|chop|dice|slice|mince|grate|mash|puree|purée|blend|process|rub|brush|coat|dredge|fry|sear|brown|roast|broil|grill|steam|poach|marinate|soak|dissolve|reduce|thicken|strain|sift|grease|line|butter|flour|working|meanwhile|in|using|once|when|gradually|slowly|carefully)\b)\S*`)
	measuredIngLineRe        = regexp.MustCompile(`(?i)^(?:[-*•◦▪▫▢]\s*)?(?:(?:about|approx\.?|approximately)\s+)?(?:(?:\d+\s+)?\d+/\d+|\d+(?:\.\d+)?(?:\s*[-–]\s*\d+(?:\.\d+)?)?|[½⅓⅔¼¾⅛⅜⅝⅞]+|\d+\s*[½⅓⅔¼¾⅛⅜⅝⅞]|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|a|an)\s*(?:\([^)]+\)\s*)?(?:cups?|c\.|tbsp\.?|tablespoons?|tsp\.?|teaspoons?|oz\.?|ounces?|lbs?\.?|pounds?|g|grams?|kg|ml|l|liters?|pinch(?:es)?|dash(?:es)?|cloves?|cans?|slices?|pieces?|stalks?|bunches?|heads?|sprigs?|packages?|pkgs?|jars?|bottles?|boxes?|bags?|sticks?|ears?|fillets?|breasts?|thighs?|medium|large|small|fresh|whole|eggs?|egg\s+yolks?|egg\s+whites?|lemons?|limes?|oranges?|onions?|shallots?|avocados?|apples?|bananas?|potatoes?|sweet\s+potatoes?|carrots?|peppers?|jalape[ñn]os?|chil(?:i|e|ies)|tomatoes?|cucumbers?|zucchinis?|tortillas?|rolls?|buns?|bay\s+lea(?:f|ves))\b`)
	saltOrOptionalRe         = regexp.MustCompile(`(?i)^(?:[-*•◦▪▫▢]\s*)?(?:(?:kosher\s+|sea\s+|fine\s+|coarse\s+|flaky\s+)?salt(?:\s+and\s+(?:(?:freshly\s+ground|cracked|coarse)\s+)?(?:black\s+|white\s+)?pepper)?\b|freshly\s+ground\s+(?:black\s+)?pepper\b|optional\s*:|to taste\b|for\s+(?:serving|garnish|dusting|greasing|the\s+pan)\b|cooking\s+spray\b|(?:extra-virgin\s+)?olive\s+oil\b|vegetable\s+oil\b|canola\s+oil\b|melted\s+butter\b|water\b)`)
	ingContinuationStartRe   = regexp.MustCompile(`(?i)^(?:\([^)]*\)|or\b|and\b|plus\b|to\s+taste\b|for\s+(?:dusting|sprinkling|serving|garnish|greasing|the\s+pan|rolling)\b|extra\b|more\b|divided\b|optional\b|at\s+room\s+temperature\b|room\s+temperature\b|softened\b|melted\b|diced\b|chopped\b|minced\b|sliced\b|grated\b|shredded\b|beaten\b|peeled\b|seeded\b|halved\b|quartered\b|rinsed\b|drained\b|undrained\b|packed\b|sifted\b|trimmed\b|scrubbed\b|cored\b|pitted\b|crushed\b|toasted\b|warmed\b|chilled\b|thawed\b|cut\s+into\b|broken\s+into\b|torn\s+into\b|such\s+as\b|preferably\b|see\s+note\b|if\s+desired\b|if\s+using\b|adjusted\b)`)
	ingPrevContinuationEndRe = regexp.MustCompile(`(?i)(?:\b(?:plus|and|or|with|into|for|of|to|from|in|on|at|as|about|approx\.?)|[,/\-&])$`)
)

func isIngredientContinuationLine(prevText, rawCandidate, cleanedCandidate string, bulletRe *regexp.Regexp) bool {
	if bulletRe.MatchString(rawCandidate) {
		return false
	}
	hasUnclosedParen := strings.Count(prevText, "(") > strings.Count(prevText, ")")
	if hasUnclosedParen || ingPrevContinuationEndRe.MatchString(prevText) {
		return true
	}
	if measuredIngLineRe.MatchString(rawCandidate) || saltOrOptionalRe.MatchString(rawCandidate) {
		return false
	}
	return ingContinuationStartRe.MatchString(cleanedCandidate)
}

// ExtractRecipeFromText extracts Ingredients and Instructions sections from Markdown/plaintext,
// including conversational headers (e.g., "Ingredients (shopper-friendly list)", "Quick method")
// and headerless bulleted-ingredients + numbered-steps recipes common in video notes and snippets.
func ExtractRecipeFromText(rawText, fallbackTitle, sourceURL string) *RecipeData {
	if strings.TrimSpace(rawText) == "" {
		return nil
	}
	lines := strings.Split(rawText, "\n")
	var ingredients []RecipeIngredient
	var instructions []RecipeInstruction
	var descriptionLines []string
	var detectedTitle string
	hasExplicitHeadingTitle := false
	mode := "preamble" // "preamble" | "ing" | "inst" | "stop"
	currentSection := ""
	stepNum := 1
	instructionsUseNumberedSteps := false
	bulletRe := regexp.MustCompile(`^(?:[-*•◦▪▫▢]|\[\s*[xX]?\s*\])\s*`)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		headerClean := strings.TrimSpace(strings.Trim(trimmed, "#*_-•▪◦▢▫: \t"))

		if plainIngHeaderRe.MatchString(trimmed) {
			mode = "ing"
			currentSection = ""
			continue
		}
		if plainInstHeaderRe.MatchString(trimmed) {
			mode = "inst"
			currentSection = ""
			continue
		}
		if plainStopHeaderRe.MatchString(trimmed) {
			if len(ingredients) > 0 && len(instructions) > 0 {
				mode = "stop"
				continue
			}
		}
		if strings.HasPrefix(trimmed, "#") && mode != "preamble" {
			lower := strings.ToLower(headerClean)
			if strings.Contains(lower, "nutrition") || strings.Contains(lower, "notes") ||
				strings.Contains(lower, "serving") || strings.Contains(lower, "tips") ||
				strings.Contains(lower, "variation") || strings.Contains(lower, "storage") {
				if len(ingredients) > 0 && len(instructions) > 0 {
					mode = "stop"
					continue
				}
			}
		}

		switch mode {
		case "preamble":
			if strings.HasPrefix(trimmed, "#") && !hasExplicitHeadingTitle && headerClean != "" {
				detectedTitle = headerClean
				hasExplicitHeadingTitle = true
			} else if detectedTitle == "" && len(trimmed) <= 70 && !strings.HasSuffix(trimmed, ".") && !strings.HasSuffix(trimmed, "!") && !strings.HasPrefix(trimmed, "#") {
				detectedTitle = headerClean
			} else if len(descriptionLines) < 2 && len(trimmed) > 20 && len(trimmed) < 280 && !strings.HasPrefix(trimmed, "#") {
				descriptionLines = append(descriptionLines, trimmed)
			}
		case "ing":
			// If numbered steps begin directly after bulleted ingredients without an explicit instructions header, switch to inst
			if len(ingredients) >= 2 && numberedStepLineRe.MatchString(trimmed) && !measuredIngLineRe.MatchString(trimmed) {
				mode = "inst"
				currentSection = ""
				instructionsUseNumberedSteps = true
				cleaned := strings.TrimSpace(stepPrefixRe.ReplaceAllString(bulletRe.ReplaceAllString(trimmed, ""), ""))
				if len(cleaned) >= 8 {
					instructions = append(instructions, RecipeInstruction{
						StepNumber: stepNum,
						Text:       cleaned,
					})
					stepNum++
				}
				continue
			}
			lower := strings.ToLower(trimmed)
			if (strings.HasPrefix(lower, "for ") || strings.HasSuffix(trimmed, ":") || strings.HasPrefix(trimmed, "###")) &&
				len(trimmed) < 45 && !strings.ContainsAny(trimmed, "0123456789") && !strings.HasPrefix(lower, "optional:") {
				currentSection = headerClean
				continue
			}
			cleaned := strings.TrimSpace(bulletRe.ReplaceAllString(trimmed, ""))
			if cleaned != "" && len(cleaned) < 200 && !strings.HasPrefix(cleaned, "![") {
				if len(ingredients) > 0 &&
					ingredients[len(ingredients)-1].Section == currentSection &&
					isIngredientContinuationLine(ingredients[len(ingredients)-1].Text, trimmed, cleaned, bulletRe) {
					ingredients[len(ingredients)-1].Text = strings.TrimSpace(ingredients[len(ingredients)-1].Text + " " + cleaned)
				} else {
					ingredients = append(ingredients, RecipeIngredient{
						Text:    cleaned,
						Section: currentSection,
					})
				}
			}
		case "inst":
			if strings.HasPrefix(trimmed, "![") {
				continue
			}
			lower := strings.ToLower(trimmed)
			if (strings.HasPrefix(lower, "for ") || (strings.HasSuffix(trimmed, ":") && len(trimmed) < 40) || strings.HasPrefix(trimmed, "###")) &&
				!strings.ContainsAny(trimmed, "0123456789") {
				currentSection = headerClean
				continue
			}
			isNumberedStep := numberedStepLineRe.MatchString(trimmed)
			isBulletedStep := bulletRe.MatchString(trimmed)
			if isNumberedStep {
				instructionsUseNumberedSteps = true
			}
			if !isNumberedStep && !isBulletedStep && len(instructions) > 0 &&
				instructions[len(instructions)-1].Section == currentSection {
				prevText := instructions[len(instructions)-1].Text
				prevEndsSentence := strings.HasSuffix(prevText, ".") || strings.HasSuffix(prevText, "!") ||
					strings.HasSuffix(prevText, "?") || strings.HasSuffix(prevText, "\"") || strings.HasSuffix(prevText, "”")
				if instructionsUseNumberedSteps || !prevEndsSentence {
					instructions[len(instructions)-1].Text = strings.TrimSpace(prevText + " " + trimmed)
					continue
				}
			}
			cleaned := strings.TrimSpace(stepPrefixRe.ReplaceAllString(bulletRe.ReplaceAllString(trimmed, ""), ""))
			if len(cleaned) >= 8 {
				instructions = append(instructions, RecipeInstruction{
					StepNumber: stepNum,
					Text:       cleaned,
					Section:    currentSection,
				})
				stepNum++
			}
		case "stop":
			// Ignore trailing commentary/serving ideas/tips after recipe
		}
	}

	// Fallback for headerless recipes (e.g., TikTok/YouTube video notes with bulleted/measured ingredients + numbered steps)
	if len(ingredients) < 2 || len(instructions) < 1 {
		var fallbackIngs []RecipeIngredient
		var fallbackInsts []RecipeInstruction
		fStep := 1
		seenStep := false
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "![") {
				continue
			}
			if plainStopHeaderRe.MatchString(trimmed) && len(fallbackIngs) >= 2 && len(fallbackInsts) >= 1 {
				break
			}
			isNumbered := numberedStepLineRe.MatchString(trimmed)
			isMeasured := measuredIngLineRe.MatchString(trimmed)
			isSaltOrOpt := saltOrOptionalRe.MatchString(trimmed)
			if isNumbered && (!isMeasured || seenStep || len(fallbackIngs) >= 2) {
				seenStep = true
				cleaned := strings.TrimSpace(stepPrefixRe.ReplaceAllString(bulletRe.ReplaceAllString(trimmed, ""), ""))
				if len(cleaned) >= 8 {
					fallbackInsts = append(fallbackInsts, RecipeInstruction{
						StepNumber: fStep,
						Text:       cleaned,
					})
					fStep++
				}
				continue
			}
			if seenStep && !isNumbered && len(fallbackInsts) > 0 {
				fallbackInsts[len(fallbackInsts)-1].Text = strings.TrimSpace(fallbackInsts[len(fallbackInsts)-1].Text + " " + trimmed)
				continue
			}
			if !seenStep {
				cleaned := strings.TrimSpace(bulletRe.ReplaceAllString(trimmed, ""))
				if len(fallbackIngs) > 0 && isIngredientContinuationLine(fallbackIngs[len(fallbackIngs)-1].Text, trimmed, cleaned, bulletRe) {
					fallbackIngs[len(fallbackIngs)-1].Text = strings.TrimSpace(fallbackIngs[len(fallbackIngs)-1].Text + " " + cleaned)
				} else if cleaned != "" && len(cleaned) < 180 && (isMeasured || isSaltOrOpt) {
					fallbackIngs = append(fallbackIngs, RecipeIngredient{Text: cleaned})
				}
			}
		}
		if len(fallbackIngs) >= 2 && len(fallbackInsts) >= 1 {
			ingredients = fallbackIngs
			instructions = fallbackInsts
		}
	}

	if len(ingredients) >= 2 && len(instructions) >= 1 {
		title := strings.TrimSpace(fallbackTitle)
		if title == "" {
			title = detectedTitle
		}
		if title == "" {
			title = "Recipe"
		}
		rec := &RecipeData{
			Title:        title,
			Description:  strings.Join(descriptionLines, " "),
			SourceURL:    sourceURL,
			Ingredients:  ingredients,
			Instructions: instructions,
		}
		rec.Normalize()
		return rec
	}
	return nil
}

// --- Smart Culinary & Contiguous-Cluster Ingredient Matcher ---

var culinaryStopWords = map[string]bool{
	"cup": true, "cups": true, "tbsp": true, "tablespoon": true, "tablespoons": true,
	"tsp": true, "teaspoon": true, "teaspoons": true, "oz": true, "ounce": true, "ounces": true,
	"lb": true, "lbs": true, "pound": true, "pounds": true, "gram": true, "grams": true,
	"kg": true, "ml": true, "liter": true, "liters": true, "pinch": true, "dash": true,
	"clove": true, "cloves": true, "slice": true, "slices": true, "can": true, "cans": true,
	"package": true, "packages": true, "large": true, "medium": true, "small": true,
	"fresh": true, "freshly": true, "dried": true, "ground": true, "coarse": true, "coarsely": true,
	"chopped": true, "minced": true, "diced": true, "sliced": true, "warm": true, "cold": true,
	"hot": true, "room": true, "temperature": true, "optional": true, "to": true, "taste": true,
	"and": true, "or": true, "of": true, "the": true, "a": true, "an": true, "for": true,
	"with": true, "into": true, "in": true, "from": true, "all": true, "purpose": true,
	"gluten": true, "free": true, "non": true, "unsalted": true, "salted": true, "extra": true,
	"virgin": true, "active": true, "dry": true, "whole": true, "half": true, "cut": true,
	"peeled": true, "deveined": true, "melted": true, "softened": true, "beaten": true,
	"divided": true, "plus": true, "more": true, "about": true, "each": true, "finely": true,
	"roughly": true, "thinly": true, "thickly": true, "cubed": true, "grated": true,
	"shredded": true, "crushed": true, "packed": true, "heaping": true, "level": true,
	"scant": true, "box": true, "bag": true, "jar": true, "bottle": true, "bunch": true,
	"sprig": true, "sprigs": true, "head": true, "heads": true, "stalk": true, "stalks": true,
	"piece": true, "pieces": true, "strip": true, "strips": true, "chunk": true, "chunks": true,
	"leaf": true, "leaves": true, "quart": true, "quarts": true, "pint": true, "pints": true,
	"raw": true, "cooked": true, "frozen": true, "thawed": true, "rinsed": true, "drained": true,
	"pitted": true, "seeded": true, "cored": true, "trimmed": true, "halved": true,
	"quartered": true, "lengthwise": true, "crosswise": true, "inch": true, "inches": true,
	"garnish": true, "serving": true, "serve": true, "see": true, "note": true, "notes": true,
	"lean": true, "excess": true, "fat": true, "removed": true, "uncooked": true,
	"boneless": true, "skinless": true, "fire": true, "roasted": true, "smoked": true,
	"one": true, "two": true, "three": true, "four": true, "five": true, "six": true,
	"seven": true, "eight": true, "nine": true, "ten": true,
}

var parentheticalNoteRe = regexp.MustCompile(`\([^)]*\)`)
var editorialRoleRe = regexp.MustCompile(`(?i)\b(?:to\s+garnish|for\s+garnish|to\s+serve|for\s+serving|for\s+topping|see\s+note\s*\d*)\b`)

func hasGarnishOrServingRole(normalizedIng string) bool {
	return strings.Contains(normalizedIng, "garnish") ||
		strings.Contains(normalizedIng, "to serve") ||
		strings.Contains(normalizedIng, "for serving") ||
		strings.Contains(normalizedIng, "for topping")
}

func isDividedIngredientLine(normalizedIng string) bool {
	return strings.Contains(normalizedIng, "divided") ||
		strings.Contains(normalizedIng, "plus more") ||
		strings.Contains(normalizedIng, "reserved") ||
		strings.Contains(normalizedIng, "or more")
}

func stepHasSplitOrRemainderPhrase(normalizedStep string) bool {
	return strings.Contains(normalizedStep, "remaining") ||
		strings.Contains(normalizedStep, "rest of") ||
		strings.Contains(normalizedStep, "other half") ||
		strings.Contains(normalizedStep, "second half") ||
		strings.Contains(normalizedStep, "reserved")
}

func stripEditorialNotes(s string) string {
	stripped := parentheticalNoteRe.ReplaceAllString(s, " ")
	hasLetter := false
	for _, r := range stripped {
		if unicode.IsLetter(r) {
			hasLetter = true
			break
		}
	}
	if hasLetter {
		s = stripped
	}
	return editorialRoleRe.ReplaceAllString(s, " ")
}

func normalizeCulinaryText(s string) string {
	// Basic accent folding for common culinary words (e.g. jalapeño -> jalapeno, sautéed -> sauteed)
	replacer := strings.NewReplacer(
		"ñ", "n", "Ñ", "n",
		"é", "e", "è", "e", "ê", "e", "ë", "e",
		"á", "a", "à", "a", "â", "a", "ä", "a",
		"í", "i", "ì", "i", "î", "i", "ï", "i",
		"ó", "o", "ò", "o", "ô", "o", "ö", "o",
		"ú", "u", "ù", "u", "û", "u", "ü", "u",
		"ç", "c",
	)
	return strings.ToLower(replacer.Replace(s))
}

func tokenizeAlnum(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// SignificantIngredientTokens returns meaningful culinary tokens for an ingredient line.
func SignificantIngredientTokens(ingredientLine string) []string {
	cleaned := stripEditorialNotes(normalizeCulinaryText(ingredientLine))
	raw := tokenizeAlnum(cleaned)
	var out []string
	for _, w := range raw {
		if len(w) < 3 || culinaryStopWords[w] {
			continue
		}
		allDigits := true
		for _, r := range w {
			if !unicode.IsDigit(r) {
				allDigits = false
				break
			}
		}
		if !allDigits {
			out = append(out, w)
		}
	}
	return out
}

func tokenSetMatches(stepTokens map[string]bool, word string) bool {
	if stepTokens[word] || stepTokens[word+"s"] || stepTokens[word+"es"] || stepTokens[word+"d"] || stepTokens[word+"ed"] {
		return true
	}
	if strings.HasSuffix(word, "s") {
		base := strings.TrimSuffix(word, "s")
		if stepTokens[base] || stepTokens[base+"d"] {
			return true
		}
	}
	if strings.HasSuffix(word, "es") {
		base := strings.TrimSuffix(word, "es")
		if stepTokens[base] || stepTokens[base+"d"] {
			return true
		}
	}
	if strings.HasSuffix(word, "d") && len(word) >= 5 {
		base := strings.TrimSuffix(word, "d")
		if stepTokens[base] || stepTokens[base+"s"] {
			return true
		}
	}
	if strings.HasSuffix(word, "ed") && len(word) >= 6 {
		base := strings.TrimSuffix(word, "ed")
		if stepTokens[base] || stepTokens[base+"s"] {
			return true
		}
	}
	if strings.HasSuffix(word, "ies") && stepTokens[strings.TrimSuffix(word, "ies")+"y"] {
		return true
	}
	if strings.HasSuffix(word, "y") && stepTokens[strings.TrimSuffix(word, "y")+"ies"] {
		return true
	}

	wStem := singularStem(word)
	if len(wStem) >= 6 {
		wPre := wStem[:2]
		wLast := wStem[len(wStem)-1]
		for tok := range stepTokens {
			tStem := singularStem(tok)
			diff := len(wStem) - len(tStem)
			if diff < -1 || diff > 1 || len(tStem) < 6 {
				continue
			}
			if tStem[:2] == wPre && tStem[len(tStem)-1] == wLast && isWithinOneEdit(wStem, tStem) {
				return true
			}
		}
	}
	return false
}

func singularStem(w string) string {
	if strings.HasSuffix(w, "ies") && len(w) > 4 {
		return strings.TrimSuffix(w, "ies") + "y"
	}
	if strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && len(w) > 4 {
		return strings.TrimSuffix(w, "s")
	}
	return w
}

func isWithinOneEdit(a, b string) bool {
	if a == b {
		return true
	}
	n, m := len(a), len(b)
	if n-m > 1 || m-n > 1 {
		return false
	}
	i, j, edits := 0, 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			i++
			j++
		} else {
			edits++
			if edits > 1 {
				return false
			}
			if n > m {
				i++
			} else if m > n {
				j++
			} else {
				i++
				j++
			}
		}
	}
	if i < n || j < m {
		edits++
	}
	return edits <= 1
}

func stepHasCompetingQualifier(stepWords []string, headNoun string, allowedQualifiers, allQualifiers map[string]bool) bool {
	for i := 1; i < len(stepWords); i++ {
		w := stepWords[i]
		if w == headNoun || w == headNoun+"s" || (strings.HasSuffix(headNoun, "s") && w == strings.TrimSuffix(headNoun, "s")) {
			prev := stepWords[i-1]
			if allQualifiers[prev] && !allowedQualifiers[prev] {
				return true
			}
		}
	}
	return false
}

func stepContainsModifierBeforeHead(stepWords []string, modifier string, heads map[string]bool) bool {
	for i, w := range stepWords {
		if tokenSetMatches(map[string]bool{w: true}, modifier) {
			maxLook := i + 3
			if maxLook >= len(stepWords) {
				maxLook = len(stepWords) - 1
			}
			for nextIdx := i + 1; nextIdx <= maxLook; nextIdx++ {
				nextSet := map[string]bool{stepWords[nextIdx]: true}
				for h := range heads {
					if tokenSetMatches(nextSet, h) {
						return true
					}
				}
			}
		}
	}
	return false
}

func stepContainsUnboundMatch(stepWords []string, word string, ingTokenSet, compoundHeads map[string]bool) bool {
	for i, stepWord := range stepWords {
		single := map[string]bool{stepWord: true}
		if tokenSetMatches(single, word) {
			if i+1 < len(stepWords) {
				nextWord := stepWords[i+1]
				if compoundHeads[nextWord] && !tokenSetMatches(single, nextWord) {
					nextSet := map[string]bool{nextWord: true}
					ingHasHead := false
					for ingTok := range ingTokenSet {
						if tokenSetMatches(nextSet, ingTok) {
							ingHasHead = true
							break
						}
					}
					if !ingHasHead {
						continue
					}
				}
			}
			return true
		}
	}
	return false
}

// StepMentionsIngredient checks whether a recipe step mentions an ingredient line using culinary disambiguation.
func StepMentionsIngredient(stepText, ingredientLine string, isFinalStep bool) bool {
	normalizedStep := normalizeCulinaryText(stepText)
	rawNormalizedIng := normalizeCulinaryText(ingredientLine)
	normalizedIng := stripEditorialNotes(rawNormalizedIng)

	stepWords := tokenizeAlnum(normalizedStep)
	if len(stepWords) == 0 {
		return false
	}
	stepTokens := make(map[string]bool, len(stepWords))
	for _, w := range stepWords {
		stepTokens[w] = true
	}

	ingWords := SignificantIngredientTokens(normalizedIng)
	if len(ingWords) == 0 {
		return false
	}
	ingTokenSet := make(map[string]bool, len(ingWords))
	for _, w := range ingWords {
		ingTokenSet[w] = true
	}

	isGarnish := hasGarnishOrServingRole(rawNormalizedIng)
	garnishKeywords := []string{"garnish", "garnishes", "serve", "serving", "top", "topping", "toppings", "sprinkle", "finish", "divide", "plate", "platter"}
	hasGarnishVerb := false
	for _, k := range garnishKeywords {
		if stepTokens[k] {
			hasGarnishVerb = true
			break
		}
	}

	transformativeNouns := map[string]bool{
		"powder": true, "paste": true, "extract": true, "essence": true,
		"broth": true, "stock": true, "bouillon": true,
		"starch": true, "flour": true, "meal": true,
		"vinegar": true, "oil": true, "juice": true, "zest": true,
	}
	brothSynonyms := []string{"broth", "stock", "bouillon"}
	activeTransformative := make(map[string]bool)
	for _, w := range ingWords {
		if transformativeNouns[w] {
			activeTransformative[w] = true
		}
	}

	for trans := range activeTransformative {
		if trans == "broth" || trans == "stock" || trans == "bouillon" {
			hasBroth := false
			for _, b := range brothSynonyms {
				if tokenSetMatches(stepTokens, b) {
					hasBroth = true
					break
				}
			}
			if !hasBroth {
				return false
			}
		} else if trans == "powder" {
			if !tokenSetMatches(stepTokens, trans) && !stepTokens["spice"] && !stepTokens["spices"] && !stepTokens["seasoning"] && !stepTokens["seasonings"] {
				return false
			}
		} else {
			if !tokenSetMatches(stepTokens, trans) {
				return false
			}
		}
	}

	pepperSpecifiers := map[string]bool{
		"jalapeno": true, "jalapenos": true, "bell": true, "serrano": true, "poblano": true,
		"habanero": true, "anaheim": true, "cayenne": true, "chili": true, "chile": true,
		"chipotle": true, "banana": true, "cubanelle": true, "padron": true, "shishito": true,
		"sweet": true, "green": true, "red": true, "yellow": true, "orange": true, "mini": true, "roasted": true,
	}
	hasPepperWord := ingTokenSet["pepper"] || ingTokenSet["peppers"]
	hasPepperSpec := false
	for _, w := range ingWords {
		if pepperSpecifiers[w] {
			hasPepperSpec = true
			break
		}
	}

	genericHeads := []string{"pepper", "peppers", "oil", "vinegar", "onion", "onions", "sugar", "wine", "sauce", "milk", "cream", "butter", "salt", "broth", "stock", "paste", "juice", "zest", "flour", "starch"}
	qualifiers := map[string]bool{
		"olive": true, "sesame": true, "vegetable": true, "canola": true, "coconut": true, "peanut": true,
		"avocado": true, "sunflower": true, "white": true, "red": true, "balsamic": true, "apple": true,
		"cider": true, "rice": true, "distilled": true, "malt": true, "sherry": true, "yellow": true,
		"green": true, "sweet": true, "spring": true, "brown": true, "powdered": true, "confectioners": true,
		"granulated": true, "caster": true, "soy": true, "fish": true, "worcestershire": true, "hot": true,
		"bbq": true, "barbecue": true, "tomato": true, "marinara": true, "oyster": true, "hoisin": true,
		"almond": true, "oat": true, "evaporated": true, "condensed": true, "heavy": true, "sour": true,
		"kosher": true, "sea": true, "celery": true, "garlic": true,
		"beef": true, "chicken": true, "pork": true, "turkey": true, "mushroom": true, "bone": true,
		"curry": true, "chili": true, "chile": true, "lemon": true, "lime": true, "orange": true,
		"corn": true, "potato": true, "tapioca": true, "wheat": true,
	}

	candidateWords := append([]string(nil), ingWords...)

	if len(activeTransformative) > 0 {
		allowedHeads := make(map[string]bool)
		for k := range activeTransformative {
			allowedHeads[k] = true
		}
		if activeTransformative["broth"] || activeTransformative["stock"] || activeTransformative["bouillon"] {
			for _, b := range brothSynonyms {
				allowedHeads[b] = true
			}
		}
		var filtered []string
		for _, w := range candidateWords {
			if activeTransformative[w] || stepContainsModifierBeforeHead(stepWords, w, allowedHeads) {
				filtered = append(filtered, w)
			}
		}
		candidateWords = filtered
	}

	if hasPepperWord && hasPepperSpec {
		isSeasoning := strings.Contains(normalizedStep, "salt and pepper") ||
			strings.Contains(normalizedStep, "salt & pepper") ||
			strings.Contains(normalizedStep, "black pepper") ||
			strings.Contains(normalizedStep, "white pepper") ||
			strings.Contains(normalizedStep, "ground pepper") ||
			strings.Contains(normalizedStep, "cracked pepper") ||
			strings.Contains(normalizedStep, "pepper to taste")
		if isSeasoning || !stepTokens["peppers"] {
			var filtered []string
			for _, w := range candidateWords {
				if w != "pepper" && w != "peppers" {
					filtered = append(filtered, w)
				}
			}
			candidateWords = filtered
		}
	}

	ingQuals := make(map[string]bool)
	for _, w := range ingWords {
		if qualifiers[w] {
			ingQuals[w] = true
		}
	}
	if len(ingQuals) > 0 {
		for _, head := range genericHeads {
			if !ingTokenSet[head] {
				continue
			}
			stepHasQual := false
			for q := range ingQuals {
				if tokenSetMatches(stepTokens, q) {
					stepHasQual = true
					break
				}
			}
			if !stepHasQual {
				if stepHasCompetingQualifier(stepWords, head, ingQuals, qualifiers) {
					var filtered []string
					for _, w := range candidateWords {
						if w != head && w != head+"s" && strings.TrimSuffix(w, "s") != head {
							filtered = append(filtered, w)
						}
					}
					candidateWords = filtered
				}
				if head == "sauce" || head == "milk" || head == "paste" {
					var filtered []string
					for _, w := range candidateWords {
						if w != head {
							filtered = append(filtered, w)
						}
					}
					candidateWords = filtered
				}
				if isGarnish && !isFinalStep && !hasGarnishVerb {
					var filtered []string
					for _, w := range candidateWords {
						if w != head && w != head+"s" && strings.TrimSuffix(w, "s") != head {
							filtered = append(filtered, w)
						}
					}
					candidateWords = filtered
				}
			}
		}
	}

	compoundHeads := map[string]bool{
		"sauce": true, "sauces": true, "butter": true, "oil": true, "oils": true,
		"vinegar": true, "milk": true, "cream": true, "paste": true, "powder": true,
		"flour": true, "broth": true, "stock": true, "extract": true, "dressing": true,
		"syrup": true, "starch": true,
	}

	for _, word := range candidateWords {
		if stepContainsUnboundMatch(stepWords, word, ingTokenSet, compoundHeads) {
			return true
		}
	}
	return false
}

// MatchedIngredientIndices returns the set of ingredient indices used in stepIndex,
// applying lexical disambiguation, sequential prior-step consumption, and contiguous-cluster gap pruning.
func MatchedIngredientIndices(stepIndex int, steps, ingredients []string) map[int]bool {
	if stepIndex < 0 || stepIndex >= len(steps) || len(ingredients) == 0 {
		return make(map[int]bool)
	}

	garnishKeywords := []string{"garnish", "garnishes", "serve", "serving", "top", "topping", "toppings", "sprinkle", "finish", "divide", "plate", "platter"}
	sharedHeads := []string{"oil", "onion", "onions", "vinegar", "sugar", "flour", "garlic", "butter", "pepper", "peppers", "salt", "broth", "stock", "sauce", "milk", "cream", "cheese"}
	collectiveTriggers := []string{"spice", "spices", "seasoning", "seasonings", "herb", "herbs"}
	spiceAndHerbLexicon := map[string]bool{
		"cumin": true, "paprika": true, "cinnamon": true, "coriander": true, "turmeric": true,
		"cayenne": true, "oregano": true, "thyme": true, "rosemary": true, "basil": true,
		"nutmeg": true, "clove": true, "cloves": true, "allspice": true, "cardamom": true,
		"ginger": true, "curry": true, "masala": true, "garam": true, "fennel": true,
		"dill": true, "bay": true, "parsley": true, "cilantro": true, "sage": true,
		"marjoram": true, "tarragon": true, "zaatar": true, "sumac": true, "saffron": true,
		"fenugreek": true, "caraway": true, "anise": true, "mustard": true, "cajun": true,
		"creole": true, "tajin": true, "chili": true, "chile": true, "powder": true,
		"flakes": true, "peppercorn": true, "peppercorns": true, "seasoning": true,
		"spice": true, "spices": true, "herb": true, "herbs": true,
	}

	isGarnishIng := make([]bool, len(ingredients))
	isDividedIng := make([]bool, len(ingredients))
	for i, ing := range ingredients {
		norm := normalizeCulinaryText(ing)
		isGarnishIng[i] = hasGarnishOrServingRole(norm)
		isDividedIng[i] = isDividedIngredientLine(norm)
	}

	matchedInGarnishStep := make(map[int]bool)
	everExplicitlyMatched := make(map[int]bool)
	for sIdx, sText := range steps {
		finalFlag := sIdx == len(steps)-1
		sWords := tokenizeAlnum(normalizeCulinaryText(sText))
		sTokens := make(map[string]bool, len(sWords))
		for _, w := range sWords {
			sTokens[w] = true
		}
		isGarnishStep := finalFlag
		if !isGarnishStep {
			for _, k := range garnishKeywords {
				if sTokens[k] {
					isGarnishStep = true
					break
				}
			}
		}
		for iIdx, ing := range ingredients {
			if StepMentionsIngredient(sText, ing, finalFlag) {
				everExplicitlyMatched[iIdx] = true
				if isGarnishIng[iIdx] && isGarnishStep {
					matchedInGarnishStep[iIdx] = true
				}
			}
		}
	}

	consumedByEarlierSteps := make(map[int]bool)

	for sIdx := 0; sIdx <= stepIndex; sIdx++ {
		stepText := steps[sIdx]
		isFinalStep := sIdx == len(steps)-1
		normalizedStep := normalizeCulinaryText(stepText)
		stepWords := tokenizeAlnum(normalizedStep)
		stepTokens := make(map[string]bool, len(stepWords))
		for _, w := range stepWords {
			stepTokens[w] = true
		}
		isGarnishStep := isFinalStep
		if !isGarnishStep {
			for _, k := range garnishKeywords {
				if stepTokens[k] {
					isGarnishStep = true
					break
				}
			}
		}
		stepAllowsReuse := stepHasSplitOrRemainderPhrase(normalizedStep)

		matched := make(map[int]bool)
		for idx, ing := range ingredients {
			if isGarnishIng[idx] && !isGarnishStep && matchedInGarnishStep[idx] {
				continue
			}
			if StepMentionsIngredient(stepText, ing, isFinalStep) {
				matched[idx] = true
			}
		}

		for idx := range matched {
			if consumedByEarlierSteps[idx] && !isDividedIng[idx] && !stepAllowsReuse {
				delete(matched, idx)
			}
		}

		if len(matched) > 1 {
			for _, head := range sharedHeads {
				if !tokenSetMatches(stepTokens, head) {
					continue
				}
				headSet := map[string]bool{head: true}
				var matchingHead []int
				for idx := range matched {
					for _, t := range SignificantIngredientTokens(ingredients[idx]) {
						if tokenSetMatches(headSet, t) {
							matchingHead = append(matchingHead, idx)
							break
						}
					}
				}
				if len(matchingHead) <= 1 {
					continue
				}

				var explicitlyQualified []int
				for _, idx := range matchingHead {
					for _, t := range SignificantIngredientTokens(ingredients[idx]) {
						if !tokenSetMatches(headSet, t) && tokenSetMatches(stepTokens, t) {
							explicitlyQualified = append(explicitlyQualified, idx)
							break
						}
					}
				}
				if len(explicitlyQualified) > 0 {
					keep := make(map[int]bool)
					for _, idx := range explicitlyQualified {
						keep[idx] = true
					}
					for _, idx := range matchingHead {
						if !keep[idx] {
							delete(matched, idx)
						}
					}
					continue
				}

				var unqualified []int
				for _, idx := range matchingHead {
					otherCount := 0
					for _, t := range SignificantIngredientTokens(ingredients[idx]) {
						if !tokenSetMatches(headSet, t) {
							otherCount++
						}
					}
					if otherCount == 0 {
						unqualified = append(unqualified, idx)
					}
				}
				if len(unqualified) > 0 {
					keep := make(map[int]bool)
					for _, idx := range unqualified {
						keep[idx] = true
					}
					for _, idx := range matchingHead {
						if !keep[idx] {
							delete(matched, idx)
						}
					}
					continue
				}

				var unusedEarlier []int
				for _, idx := range matchingHead {
					if !consumedByEarlierSteps[idx] {
						unusedEarlier = append(unusedEarlier, idx)
					}
				}
				if len(unusedEarlier) > 0 && len(unusedEarlier) < len(matchingHead) {
					keep := make(map[int]bool)
					for _, idx := range unusedEarlier {
						keep[idx] = true
					}
					for _, idx := range matchingHead {
						if !keep[idx] {
							delete(matched, idx)
						}
					}
				}
			}

			// Contiguous-cluster gap pruning
			var sorted []int
			for idx := range matched {
				sorted = append(sorted, idx)
			}
			sort.Ints(sorted)
			if len(sorted) >= 3 {
				var clusters [][]int
				for _, idx := range sorted {
					if len(clusters) > 0 {
						last := clusters[len(clusters)-1]
						if idx-last[len(last)-1] <= 2 {
							clusters[len(clusters)-1] = append(last, idx)
							continue
						}
					}
					clusters = append(clusters, []int{idx})
				}
				var primary []int
				for _, c := range clusters {
					if len(c) > len(primary) {
						primary = c
					}
				}
				if len(primary) >= 2 {
					pMin := primary[0]
					pMax := primary[len(primary)-1]
					primaryTokens := make(map[string]bool)
					for _, pIdx := range primary {
						for _, t := range SignificantIngredientTokens(ingredients[pIdx]) {
							primaryTokens[t] = true
						}
					}
					for _, c := range clusters {
						if len(c) != 1 {
							continue
						}
						outlierIdx := c[0]
						gap := outlierIdx - pMax - 1
						if outlierIdx < pMin {
							gap = pMin - outlierIdx - 1
						}
						if gap < 3 {
							continue
						}
						sharesWord := false
						for _, t := range SignificantIngredientTokens(ingredients[outlierIdx]) {
							if primaryTokens[t] {
								sharesWord = true
								break
							}
						}
						usedEarlier := consumedByEarlierSteps[outlierIdx]
						usedLater := false
						for nextIdx := sIdx + 1; nextIdx < len(steps); nextIdx++ {
							if StepMentionsIngredient(steps[nextIdx], ingredients[outlierIdx], nextIdx == len(steps)-1) {
								usedLater = true
								break
							}
						}
						if sharesWord || usedEarlier || usedLater {
							delete(matched, outlierIdx)
						}
					}
				}
			}
		}

		// Unclaimed Interior Gap & Collective Spice/Seasoning Bridging
		var postPruneSorted []int
		for idx := range matched {
			postPruneSorted = append(postPruneSorted, idx)
		}
		sort.Ints(postPruneSorted)
		if len(postPruneSorted) >= 2 {
			for pairIdx := 0; pairIdx < len(postPruneSorted)-1; pairIdx++ {
				low := postPruneSorted[pairIdx]
				high := postPruneSorted[pairIdx+1]
				gapCount := high - low - 1
				if gapCount >= 1 && gapCount <= 6 {
					allUnclaimed := true
					for k := low + 1; k < high; k++ {
						if everExplicitlyMatched[k] || consumedByEarlierSteps[k] {
							allUnclaimed = false
							break
						}
					}
					if allUnclaimed {
						for k := low + 1; k < high; k++ {
							matched[k] = true
						}
					}
				}
			}
		}

		hasCollectiveTrigger := false
		for _, tr := range collectiveTriggers {
			if stepTokens[tr] {
				hasCollectiveTrigger = true
				break
			}
		}
		if hasCollectiveTrigger {
			for iIdx, ing := range ingredients {
				if everExplicitlyMatched[iIdx] || consumedByEarlierSteps[iIdx] {
					continue
				}
				for _, tok := range SignificantIngredientTokens(ing) {
					if spiceAndHerbLexicon[tok] {
						matched[iIdx] = true
						break
					}
				}
			}
		}

		if sIdx == stepIndex {
			return matched
		}
		for m := range matched {
			consumedByEarlierSteps[m] = true
		}
	}

	return make(map[int]bool)
}

// --- Terminal Recipe Card Formatter (for `stash show`, `stash find` fzf preview, and `stash tui`) ---

var (
	recipeBadgeStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("230")).
				Background(lipgloss.Color("166")).
				Padding(0, 1)

	recipeTitleStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("214"))

	recipeMetaStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("180")).
			Bold(true)

	recipeSectionStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("208"))

	recipeStepBadgeStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("214"))

	recipeDimStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("244"))

	recipeCardBoxStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(lipgloss.Color("166")).
				Padding(0, 2)
)

// FormatRecipeCardANSI renders a styled Uniform Recipe Card for terminal display
// (used in `stash show`, the `stash find` fzf previewer, and `stash tui` detail view).
func (r *RecipeData) FormatRecipeCardANSI(maxWidth int) string {
	if r == nil || !r.HasContent() {
		return ""
	}
	if (os.Getenv("STASH_FORCE_MD") != "" || os.Getenv("FZF_PREVIEW_COLUMNS") != "") && os.Getenv("STASH_NO_MD") == "" {
		lipgloss.SetColorProfile(termenv.ANSI256)
	}
	r.Normalize()
	if maxWidth <= 20 {
		maxWidth = 78
	}
	innerWidth := maxWidth - 6
	if innerWidth < 36 {
		innerWidth = 36
	}
	if innerWidth > 92 {
		innerWidth = 92
	}

	var b strings.Builder

	// Header row
	b.WriteString(recipeBadgeStyle.Render("🍴 RECIPE CARD"))
	if r.Category != "" || r.Cuisine != "" {
		var tags []string
		if r.Category != "" {
			tags = append(tags, r.Category)
		}
		if r.Cuisine != "" {
			tags = append(tags, r.Cuisine)
		}
		b.WriteString("  " + recipeDimStyle.Render(strings.Join(tags, " • ")))
	}
	b.WriteString("\n")

	// Title & Author
	b.WriteString(recipeTitleStyle.Render(r.Title) + "\n")
	if r.Author != "" {
		b.WriteString(recipeDimStyle.Render("By "+r.Author) + "\n")
	}
	if r.Description != "" {
		b.WriteString(recipeDimStyle.Render(WrapText(r.Description, innerWidth)) + "\n")
	}

	// Meta Bar (Prep | Cook | Total | Yield)
	var metaParts []string
	if r.PrepTime != "" {
		metaParts = append(metaParts, "Prep: "+r.PrepTime)
	}
	if r.CookTime != "" {
		metaParts = append(metaParts, "Cook: "+r.CookTime)
	}
	if r.TotalTime != "" {
		metaParts = append(metaParts, "Total: "+r.TotalTime)
	}
	if r.Yield != "" {
		metaParts = append(metaParts, "Yield: "+r.Yield)
	}
	if len(r.CookHistory) > 0 {
		lastEntry := r.CookHistory[len(r.CookHistory)-1]
		lastDate := lastEntry.CookedAt
		if t, ok := ParseCookTime(lastEntry.CookedAt); ok {
			lastDate = t.Local().Format("2006-01-02")
		}
		if len(r.CookHistory) == 1 {
			metaParts = append(metaParts, fmt.Sprintf("Cooked: %s", lastDate))
		} else {
			metaParts = append(metaParts, fmt.Sprintf("Cooked: %dx (last %s)", len(r.CookHistory), lastDate))
		}
	}
	if len(metaParts) > 0 {
		b.WriteString("\n" + recipeMetaStyle.Render("⏱  "+strings.Join(metaParts, "   │   ")) + "\n")
	}

	// Ingredients
	if len(r.Ingredients) > 0 {
		b.WriteString("\n" + recipeSectionStyle.Render(fmt.Sprintf("INGREDIENTS (%d)", len(r.Ingredients))) + "\n")
		var curSec string
		for _, ing := range r.Ingredients {
			if ing.Section != "" && ing.Section != curSec {
				curSec = ing.Section
				b.WriteString("  " + recipeMetaStyle.Render("["+curSec+"]") + "\n")
			}
			b.WriteString("  • " + ing.Text + "\n")
		}
	}

	// Instructions
	if len(r.Instructions) > 0 {
		b.WriteString("\n" + recipeSectionStyle.Render(fmt.Sprintf("INSTRUCTIONS (%d STEPS)", len(r.Instructions))) + "\n")
		var curSec string
		for i, step := range r.Instructions {
			if step.Section != "" && step.Section != curSec {
				curSec = step.Section
				b.WriteString("  " + recipeMetaStyle.Render("["+curSec+"]") + "\n")
			}
			num := step.StepNumber
			if num <= 0 {
				num = i + 1
			}
			prefix := fmt.Sprintf("  %s ", recipeStepBadgeStyle.Render(fmt.Sprintf("%d.", num)))
			body := step.Text
			if step.Title != "" {
				body = recipeMetaStyle.Render(step.Title+": ") + body
			}
			wrapped := WrapTextWithIndent(body, innerWidth-6, "     ")
			b.WriteString(prefix + wrapped + "\n")
		}
	}

	// Nutrition
	if len(r.Nutrition) > 0 {
		var keys []string
		for k := range r.Nutrition {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var nutParts []string
		for _, k := range keys {
			nutParts = append(nutParts, fmt.Sprintf("%s: %s", k, r.Nutrition[k]))
		}
		b.WriteString("\n" + recipeDimStyle.Render("Nutrition: "+strings.Join(nutParts, " · ")) + "\n")
	}

	// Cook Log
	if len(r.CookHistory) > 0 {
		b.WriteString("\n" + recipeSectionStyle.Render(fmt.Sprintf("COOK LOG (%d)", len(r.CookHistory))) + "\n")
		for i := len(r.CookHistory) - 1; i >= 0; i-- {
			entry := r.CookHistory[i]
			dateStr := entry.CookedAt
			if t, ok := ParseCookTime(entry.CookedAt); ok {
				dateStr = t.Local().Format("2006-01-02 15:04")
			}
			line := "  • " + dateStr
			if stars := FormatCookStars(entry.Rating); stars != "" {
				line += "  " + recipeSectionStyle.Render(stars)
			}
			if entry.Note != "" {
				line += " — " + entry.Note
			}
			b.WriteString(line + "\n")
		}
	}

	return recipeCardBoxStyle.Width(innerWidth + 4).Render(strings.TrimRight(b.String(), "\n"))
}

// WrapText wraps text to the given column width.
func WrapText(text string, width int) string {
	return WrapTextWithIndent(text, width, "")
}

// WrapTextWithIndent wraps text to width and prefixes continuation lines with indent.
func WrapTextWithIndent(text string, width int, indent string) string {
	if width <= 10 {
		return text
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return ""
	}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) > width {
			lines = append(lines, cur)
			cur = indent + w
		} else {
			cur += " " + w
		}
	}
	lines = append(lines, cur)
	return strings.Join(lines, "\n")
}
