package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
	"github.com/msjurset/gostash/internal/config"
	"github.com/msjurset/gostash/internal/model"
	"github.com/msjurset/gostash/internal/store"

	tea "github.com/charmbracelet/bubbletea"
)

var (
	amberColor    = lipgloss.Color("214")
	amberDimColor = lipgloss.Color("172")
	greenColor    = lipgloss.Color("78")
	cardBgColor   = lipgloss.Color("235")

	cookHeaderStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(amberColor)

	cookSectionStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(amberColor)

	cookMatchedIngStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("229"))

	cookCheckedIngStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("241")).
				Strikethrough(true)

	cookNormalIngStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("252"))

	cookActiveStepCardStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(amberColor).
				Padding(1, 2)

	cookPreviewStepCardStyle = lipgloss.NewStyle().
					Border(lipgloss.RoundedBorder()).
					BorderForeground(lipgloss.Color("240")).
					Foreground(lipgloss.Color("243")).
					Padding(0, 2)

	cookPillActiveStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("232")).
				Background(amberColor).
				Padding(0, 1)

	cookPillInactiveStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("250")).
				Background(lipgloss.Color("238")).
				Padding(0, 1)
)

// cookingVoicePrefs stores user preferences for the TUI Cooking Assistant voice.
type cookingVoicePrefs struct {
	VoiceName string `json:"voiceName"`
	AutoSpeak bool   `json:"autoSpeak"`
}

func cookingPrefsPath() string {
	return filepath.Join(config.Dir(), "cooking_voice.json")
}

func loadCookingVoicePrefs() cookingVoicePrefs {
	var prefs cookingVoicePrefs
	if data, err := os.ReadFile(cookingPrefsPath()); err == nil {
		_ = json.Unmarshal(data, &prefs)
	}
	if prefs.VoiceName == "" && runtime.GOOS == "darwin" {
		// Fall back to Samantha or system default on macOS
		prefs.VoiceName = "Samantha"
	}
	return prefs
}

func saveCookingVoicePrefs(prefs cookingVoicePrefs) {
	_ = os.MkdirAll(config.Dir(), 0o755)
	if data, err := json.MarshalIndent(prefs, "", "  "); err == nil {
		_ = os.WriteFile(cookingPrefsPath(), data, 0o600)
	}
}

// availableVoices returns available English TTS voices on the system.
func availableVoices() []string {
	if runtime.GOOS == "darwin" {
		out, err := exec.Command("say", "-v", "?").Output()
		if err == nil {
			var voices []string
			for _, line := range strings.Split(string(out), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				// Format: "Samantha            en_US    # Hello, my name is Samantha."
				hashIdx := strings.Index(line, "#")
				meta := line
				if hashIdx > 0 {
					meta = strings.TrimSpace(line[:hashIdx])
				}
				fields := strings.Fields(meta)
				if len(fields) >= 2 {
					locale := fields[len(fields)-1]
					if strings.HasPrefix(locale, "en_") || strings.HasPrefix(locale, "en-") {
						voiceName := strings.TrimSpace(strings.TrimSuffix(meta, locale))
						// Skip novelty voices for cleaner cycling
						lower := strings.ToLower(voiceName)
						if strings.Contains(lower, "bad news") ||
							strings.Contains(lower, "bahh") ||
							strings.Contains(lower, "bells") ||
							strings.Contains(lower, "boing") ||
							strings.Contains(lower, "bubbles") ||
							strings.Contains(lower, "cellos") ||
							strings.Contains(lower, "good news") ||
							strings.Contains(lower, "jester") ||
							strings.Contains(lower, "organ") ||
							strings.Contains(lower, "superstar") ||
							strings.Contains(lower, "trinoids") ||
							strings.Contains(lower, "whisper") ||
							strings.Contains(lower, "wobble") ||
							strings.Contains(lower, "zarvox") {
							continue
						}
						voices = append(voices, voiceName)
					}
				}
			}
			if len(voices) > 0 {
				return voices
			}
		}
		return []string{"Samantha", "Alex", "Daniel", "Karen", "Moira", "Rishi", "Tessa"}
	}
	return []string{"default"}
}

// speechPlayer manages a background TTS child process.
type speechPlayer struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	speaking bool
}

var globalSpeech = &speechPlayer{}

// keepAwakeManager prevents display sleep while the Cooking Assistant Wizard is active.
type keepAwakeManager struct {
	mu  sync.Mutex
	cmd *exec.Cmd
}

var globalKeepAwake = &keepAwakeManager{}

func (ka *keepAwakeManager) acquire() {
	ka.mu.Lock()
	defer ka.mu.Unlock()
	if ka.cmd != nil && ka.cmd.Process != nil {
		return
	}
	if runtime.GOOS == "darwin" {
		pid := fmt.Sprintf("%d", os.Getpid())
		cmd := exec.Command("caffeinate", "-d", "-i", "-w", pid)
		if err := cmd.Start(); err == nil {
			ka.cmd = cmd
		}
	}
}

func (ka *keepAwakeManager) release() {
	ka.mu.Lock()
	defer ka.mu.Unlock()
	if ka.cmd != nil && ka.cmd.Process != nil {
		_ = ka.cmd.Process.Kill()
		_, _ = ka.cmd.Process.Wait()
	}
	ka.cmd = nil
}

type speechFinishedMsg struct{}

func (sp *speechPlayer) stop() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.cmd != nil && sp.cmd.Process != nil {
		_ = sp.cmd.Process.Kill()
	}
	sp.cmd = nil
	sp.speaking = false
}

func (sp *speechPlayer) isSpeaking() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.speaking
}

func (sp *speechPlayer) speak(text, voice string) tea.Cmd {
	sp.stop()
	clean := strings.TrimSpace(text)
	if clean == "" {
		return nil
	}

	return func() tea.Msg {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			if voice != "" && voice != "default" {
				cmd = exec.Command("say", "-v", voice, clean)
			} else {
				cmd = exec.Command("say", clean)
			}
		case "linux":
			if _, err := exec.LookPath("spd-say"); err == nil {
				cmd = exec.Command("spd-say", "--wait", clean)
			} else if _, err := exec.LookPath("espeak"); err == nil {
				cmd = exec.Command("espeak", clean)
			}
		}
		if cmd == nil {
			return speechFinishedMsg{}
		}

		sp.mu.Lock()
		sp.cmd = cmd
		sp.speaking = true
		sp.mu.Unlock()

		_ = cmd.Run()

		sp.mu.Lock()
		if sp.cmd == cmd {
			sp.cmd = nil
			sp.speaking = false
		}
		sp.mu.Unlock()

		return speechFinishedMsg{}
	}
}

// cookingState holds the interactive state of the Cooking Assistant inside the TUI.
type cookingState struct {
	item           *model.Item
	recipe         *model.RecipeData
	itemTitle      string
	stepIdx        int
	ingCursor      int
	ingOffset      int
	checkedIng     map[int]bool
	prefs          cookingVoicePrefs
	voices         []string
	standaloneQuit bool
	logCooked      bool
	cookRating     int
	cookNote       textinput.Model
	editingNote    bool
}

func newCookingState(item *model.Item, rec *model.RecipeData, standalone bool) cookingState {
	prefs := loadCookingVoicePrefs()
	voices := availableVoices()
	title := rec.Title
	if title == "" && item != nil {
		title = item.Title
	}
	noteInput := textinput.New()
	noteInput.Placeholder = "Optional note (e.g. doubled garlic, 5 min less)..."
	noteInput.CharLimit = 200
	noteInput.Width = 44

	return cookingState{
		item:           item,
		recipe:         rec,
		itemTitle:      title,
		stepIdx:        0,
		ingCursor:      0,
		ingOffset:      0,
		checkedIng:     make(map[int]bool),
		prefs:          prefs,
		voices:         voices,
		standaloneQuit: standalone,
		logCooked:      true,
		cookRating:     0,
		cookNote:       noteInput,
		editingNote:    false,
	}
}

func (m *Model) persistCookedSession() {
	c := &m.cooking
	if !c.logCooked || c.recipe == nil {
		return
	}
	c.recipe.LogCook(time.Now().UTC(), c.cookRating, c.cookNote.Value())
	if c.item == nil {
		return
	}
	var meta map[string]any
	if len(c.item.Metadata) > 0 {
		_ = json.Unmarshal(c.item.Metadata, &meta)
	}
	if meta == nil {
		meta = make(map[string]any)
	}
	meta["recipe"] = c.recipe
	if raw, err := json.Marshal(meta); err == nil {
		c.item.Metadata = raw
	}
	hasRecipeTag := false
	hasCookedTag := false
	for _, t := range c.item.Tags {
		switch strings.ToLower(t.Name) {
		case "recipe":
			hasRecipeTag = true
		case "cooked":
			hasCookedTag = true
		}
	}
	if !hasRecipeTag {
		c.item.Tags = append(c.item.Tags, model.Tag{Name: "recipe"})
	}
	if !hasCookedTag {
		c.item.Tags = append(c.item.Tags, model.Tag{Name: "cooked"})
	}
	if m.store != nil {
		_ = m.store.UpdateItem(context.Background(), c.item)
	}
	if m.cursor >= 0 && m.cursor < len(m.items) && m.items[m.cursor].ID == c.item.ID {
		m.items[m.cursor] = *c.item
	}
}

func (c *cookingState) currentStepSpeechText() string {
	if c.recipe == nil || len(c.recipe.Instructions) == 0 {
		return ""
	}
	if c.stepIdx < 0 || c.stepIdx >= len(c.recipe.Instructions) {
		return ""
	}
	step := c.recipe.Instructions[c.stepIdx]
	prefix := fmt.Sprintf("Step %d.", c.stepIdx+1)
	if step.Title != "" {
		prefix += " " + step.Title + "."
	}
	return prefix + " " + step.Text
}

func (m *Model) startCookingCurrentItem() tea.Cmd {
	if m.cursor >= len(m.items) {
		return nil
	}
	item := &m.items[m.cursor]
	var archivePath string
	if item.StorePath != "" && m.files != nil {
		archivePath = m.files.Path(item.StorePath)
	}
	rec := model.ExtractOrLoadRecipe(item, archivePath)
	if rec == nil || (len(rec.Ingredients) == 0 && len(rec.Instructions) == 0) {
		m.err = fmt.Errorf("no structured recipe found on %q", item.Title)
		return nil
	}

	m.cooking = newCookingState(item, rec, false)
	m.activeView = viewCookingWizard
	m.err = nil
	globalKeepAwake.acquire()
	if m.cooking.prefs.AutoSpeak {
		return globalSpeech.speak(m.cooking.currentStepSpeechText(), m.cooking.prefs.VoiceName)
	}
	return nil
}

func (m *Model) handleCookingKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	c := &m.cooking
	if c.recipe == nil {
		globalKeepAwake.release()
		m.activeView = viewList
		return m, nil
	}
	totalSteps := len(c.recipe.Instructions)
	totalIngs := len(c.recipe.Ingredients)
	isLastStep := totalSteps > 0 && c.stepIdx == totalSteps-1

	if c.editingNote {
		switch msg.Type {
		case tea.KeyEnter, tea.KeyEsc:
			c.editingNote = false
			c.cookNote.Blur()
			return m, nil
		default:
			var cmd tea.Cmd
			c.cookNote, cmd = c.cookNote.Update(msg)
			return m, cmd
		}
	}

	switch msg.String() {
	case "esc", "q":
		globalSpeech.stop()
		globalKeepAwake.release()
		if c.standaloneQuit {
			return m, tea.Quit
		}
		m.activeView = viewDetail
		return m, nil

	case "f", "F":
		if isLastStep {
			globalSpeech.stop()
			globalKeepAwake.release()
			m.persistCookedSession()
			if c.standaloneQuit {
				return m, tea.Quit
			}
			m.activeView = viewDetail
			return m, nil
		}
		return m, nil

	case "t", "T":
		if isLastStep {
			c.logCooked = !c.logCooked
		}
		return m, nil

	case "m", "M":
		if isLastStep && c.logCooked {
			c.editingNote = true
			c.cookNote.Focus()
			return m, textinput.Blink
		}
		return m, nil

	case "0", "1", "2", "3", "4", "5":
		if isLastStep && c.logCooked {
			r := int(msg.String()[0] - '0')
			if c.cookRating == r {
				c.cookRating = 0
			} else {
				c.cookRating = r
			}
		}
		return m, nil

	case " ", "right", "l", "n":
		if c.stepIdx < totalSteps-1 {
			c.stepIdx++
			if c.prefs.AutoSpeak {
				return m, globalSpeech.speak(c.currentStepSpeechText(), c.prefs.VoiceName)
			}
			globalSpeech.stop()
		}
		return m, nil

	case "backspace", "left", "h", "p", "b":
		if c.stepIdx > 0 {
			c.stepIdx--
			if c.prefs.AutoSpeak {
				return m, globalSpeech.speak(c.currentStepSpeechText(), c.prefs.VoiceName)
			}
			globalSpeech.stop()
		}
		return m, nil

	case "down", "j":
		if totalIngs > 0 && c.ingCursor < totalIngs-1 {
			c.ingCursor++
		}
		return m, nil

	case "up", "k":
		if totalIngs > 0 && c.ingCursor > 0 {
			c.ingCursor--
		}
		return m, nil

	case "x", "enter":
		if totalIngs > 0 && c.ingCursor < totalIngs {
			c.checkedIng[c.ingCursor] = !c.checkedIng[c.ingCursor]
		}
		return m, nil

	case "s", "a":
		c.prefs.AutoSpeak = !c.prefs.AutoSpeak
		saveCookingVoicePrefs(c.prefs)
		if c.prefs.AutoSpeak {
			return m, globalSpeech.speak(c.currentStepSpeechText(), c.prefs.VoiceName)
		}
		globalSpeech.stop()
		return m, nil

	case "v":
		if len(c.voices) > 0 {
			idx := 0
			for i, v := range c.voices {
				if strings.EqualFold(v, c.prefs.VoiceName) {
					idx = (i + 1) % len(c.voices)
					break
				}
			}
			c.prefs.VoiceName = c.voices[idx]
			saveCookingVoicePrefs(c.prefs)
			sample := fmt.Sprintf("Voice set to %s.", c.prefs.VoiceName)
			return m, globalSpeech.speak(sample, c.prefs.VoiceName)
		}
		return m, nil
	}

	return m, nil
}

func (m Model) viewCooking() string {
	c := m.cooking
	if c.recipe == nil {
		return "No recipe loaded."
	}

	w := m.width
	if w < 60 {
		w = 80
	}
	h := m.height
	if h < 20 {
		h = 24
	}

	// Top header bar
	title := c.itemTitle
	if len(title) > w-42 && w > 50 {
		title = title[:w-45] + "..."
	}
	headerText := fmt.Sprintf("  🍳 COOKING ASSISTANT — %s", title)
	header := cookHeaderStyle.Width(w).Render(headerText)

	// Determine matched ingredients for the current step
	stepStrings := make([]string, len(c.recipe.Instructions))
	for i, inst := range c.recipe.Instructions {
		stepStrings[i] = inst.Text
	}
	ingStrings := make([]string, len(c.recipe.Ingredients))
	for i, ing := range c.recipe.Ingredients {
		ingStrings[i] = ing.Text
	}
	matchedSet := model.MatchedIngredientIndices(c.stepIdx, stepStrings, ingStrings)

	// Split layout dimensions
	leftWidth := w * 36 / 100
	if leftWidth < 28 {
		leftWidth = 28
	}
	if leftWidth > 48 {
		leftWidth = 48
	}
	rightWidth := w - leftWidth - 3
	if rightWidth < 30 {
		rightWidth = 30
	}
	bodyHeight := h - 3 // header + status bar

	// --- LEFT PANE: Pinned Ingredients Checklist ---
	var leftBuilder strings.Builder
	checkedCount := 0
	for _, v := range c.checkedIng {
		if v {
			checkedCount++
		}
	}
	ingHeader := fmt.Sprintf("INGREDIENTS (%d/%d)", checkedCount, len(c.recipe.Ingredients))
	leftBuilder.WriteString(cookSectionStyle.Render(ingHeader) + "\n")
	leftBuilder.WriteString(dimStyle.Render(strings.Repeat("─", leftWidth-2)) + "\n")

	type renderedIngRow struct {
		ingIdx int
		text   string
	}
	var rows []renderedIngRow
	lastSection := ""
	for i, ing := range c.recipe.Ingredients {
		if ing.Section != "" && ing.Section != lastSection {
			lastSection = ing.Section
			rows = append(rows, renderedIngRow{
				ingIdx: -1,
				text:   cookSectionStyle.Render("▸ " + strings.ToUpper(lastSection)),
			})
		}

		isMatched := matchedSet[i]
		isChecked := c.checkedIng[i]
		isCursor := i == c.ingCursor

		checkbox := "[ ]"
		if isChecked {
			checkbox = "[✓]"
		}
		cursorMark := " "
		if isCursor {
			cursorMark = "❯"
		}

		lineText := ing.Text
		maxIngChars := leftWidth - 8
		if isMatched {
			maxIngChars -= 9
		}
		if maxIngChars < 12 {
			maxIngChars = 12
		}
		runes := []rune(lineText)
		if len(runes) > maxIngChars {
			lineText = string(runes[:maxIngChars-1]) + "…"
		}

		var styledLine string
		if isChecked {
			styledLine = fmt.Sprintf("%s%s %s", cursorMark, selectedCheckStyle.Render(checkbox), cookCheckedIngStyle.Render(lineText))
		} else if isMatched {
			badge := lipgloss.NewStyle().Foreground(lipgloss.Color("232")).Background(amberColor).Bold(true).Render(fmt.Sprintf(" S%d ", c.stepIdx+1))
			styledLine = fmt.Sprintf("%s%s %s %s", cursorMark, cookSectionStyle.Render("●"), cookMatchedIngStyle.Render(lineText), badge)
		} else if isCursor {
			styledLine = fmt.Sprintf("%s%s %s", cookSectionStyle.Render(cursorMark), checkbox, cookNormalIngStyle.Bold(true).Render(lineText))
		} else {
			styledLine = fmt.Sprintf("%s%s %s", cursorMark, dimStyle.Render(checkbox), cookNormalIngStyle.Render(lineText))
		}
		rows = append(rows, renderedIngRow{ingIdx: i, text: styledLine})
	}

	maxLeftRows := bodyHeight - 3
	if maxLeftRows < 5 {
		maxLeftRows = 5
	}
	// Keep ingCursor visible
	cursorRowIdx := 0
	for rIdx, r := range rows {
		if r.ingIdx == c.ingCursor {
			cursorRowIdx = rIdx
			break
		}
	}
	startRow := 0
	if cursorRowIdx >= maxLeftRows {
		startRow = cursorRowIdx - maxLeftRows + 1
	}
	endRow := startRow + maxLeftRows
	if endRow > len(rows) {
		endRow = len(rows)
	}
	for _, r := range rows[startRow:endRow] {
		leftBuilder.WriteString(r.text + "\n")
	}

	leftPane := lipgloss.NewStyle().
		Width(leftWidth).
		Height(bodyHeight).
		Padding(0, 1).
		Border(lipgloss.NormalBorder(), false, true, false, false).
		BorderForeground(lipgloss.Color("238")).
		Render(leftBuilder.String())

	// --- RIGHT PANE: Step Progress + Active Step Card + Next Step Preview ---
	var rightBuilder strings.Builder

	totalSteps := len(c.recipe.Instructions)
	if totalSteps == 0 {
		rightBuilder.WriteString(dimStyle.Render("No step-by-step instructions available."))
	} else {
		// Top toolbar: Speak + Voice pills
		autoPill := cookPillInactiveStyle.Render("🔇 Speak: OFF (s)")
		if c.prefs.AutoSpeak {
			autoPill = cookPillActiveStyle.Render("🔊 Speak: ON (s)")
		}

		voiceName := c.prefs.VoiceName
		if voiceName == "" {
			voiceName = "Default"
		}
		voicePill := cookPillInactiveStyle.Render(fmt.Sprintf("🗣 %s (v)", voiceName))

		rightBuilder.WriteString(fmt.Sprintf("%s  %s\n\n", autoPill, voicePill))

		// Step progress bar
		barWidth := rightWidth - 20
		if barWidth < 10 {
			barWidth = 10
		}
		if barWidth > 40 {
			barWidth = 40
		}
		filled := (c.stepIdx + 1) * barWidth / totalSteps
		if filled < 1 {
			filled = 1
		}
		if filled > barWidth {
			filled = barWidth
		}
		bar := cookSectionStyle.Render(strings.Repeat("━", filled)) + dimStyle.Render(strings.Repeat("╌", barWidth-filled))
		stepCountLabel := cookSectionStyle.Render(fmt.Sprintf("STEP %d OF %d", c.stepIdx+1, totalSteps))
		rightBuilder.WriteString(fmt.Sprintf("%s   %s\n\n", stepCountLabel, bar))

		// Active Step Card
		step := c.recipe.Instructions[c.stepIdx]
		var cardInner strings.Builder
		if step.Section != "" {
			cardInner.WriteString(cookSectionStyle.Render("▸ "+strings.ToUpper(step.Section)) + "\n")
		}
		if step.Title != "" {
			cardInner.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255")).Render(step.Title) + "\n\n")
		}

		cardContentWidth := rightWidth - 8
		if cardContentWidth < 24 {
			cardContentWidth = 24
		}
		wrappedText := lipgloss.NewStyle().Width(cardContentWidth).Foreground(lipgloss.Color("255")).Render(step.Text)
		cardInner.WriteString(wrappedText)

		// Matched ingredients callout inside the step card
		if len(matchedSet) > 0 {
			cardInner.WriteString("\n\n" + dimStyle.Render(strings.Repeat("─", cardContentWidth)) + "\n")
			cardInner.WriteString(cookSectionStyle.Render("🔥 Ingredients in this step:") + "\n")
			for idx, ing := range c.recipe.Ingredients {
				if matchedSet[idx] {
					bullet := "•"
					if c.checkedIng[idx] {
						bullet = "✓"
					}
					cardInner.WriteString("  " + cookMatchedIngStyle.Render(bullet+" "+ing.Text) + "\n")
				}
			}
		}

		activeCard := cookActiveStepCardStyle.Width(rightWidth - 4).Render(strings.TrimRight(cardInner.String(), "\n"))
		rightBuilder.WriteString(activeCard + "\n")

		// Underneath Next Step Preview Card (card-stack look)
		if c.stepIdx+1 < totalSteps {
			nextStep := c.recipe.Instructions[c.stepIdx+1]
			nextPreview := nextStep.Text
			if len(nextPreview) > cardContentWidth*2 {
				nextPreview = nextPreview[:cardContentWidth*2-3] + "..."
			}
			previewHeader := fmt.Sprintf("NEXT UP — STEP %d", c.stepIdx+2)
			if nextStep.Title != "" {
				previewHeader += ": " + nextStep.Title
			}
			previewBody := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("246")).Render(previewHeader) + "\n" +
				lipgloss.NewStyle().Width(cardContentWidth).Foreground(lipgloss.Color("242")).Render(nextPreview)
			previewCard := cookPreviewStepCardStyle.Width(rightWidth - 4).Render(previewBody)
			rightBuilder.WriteString(previewCard)
		} else {
			var finishBuilder strings.Builder
			finishBuilder.WriteString(lipgloss.NewStyle().Foreground(greenColor).Bold(true).Render("🎉 FINAL STEP — FINISH COOKING") + "\n")

			cbBox := "[ ]"
			if c.logCooked {
				cbBox = selectedCheckStyle.Render("[✓]")
			}
			finishBuilder.WriteString(fmt.Sprintf("%s Log recipe as cooked %s\n", cbBox, dimStyle.Render("(t: toggle)")))

			if c.logCooked {
				stars := "☆ ☆ ☆ ☆ ☆"
				if c.cookRating > 0 {
					stars = cookSectionStyle.Render(model.FormatCookStars(c.cookRating))
				}
				finishBuilder.WriteString(fmt.Sprintf("    Rating: %s %s\n", stars, dimStyle.Render("(1-5: rate, 0: clear)")))
				if c.editingNote {
					finishBuilder.WriteString("    Note:   " + c.cookNote.View() + " " + dimStyle.Render("(Enter: done)") + "\n")
				} else {
					noteVal := strings.TrimSpace(c.cookNote.Value())
					if noteVal == "" {
						noteVal = dimStyle.Render("(none)")
					}
					finishBuilder.WriteString(fmt.Sprintf("    Note:   %s %s\n", noteVal, dimStyle.Render("(m: edit note)")))
				}
			}

			finishBtn := lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("232")).
				Background(greenColor).
				Padding(0, 2).
				Render("✓ Finish Cooking (f)")
			finishBuilder.WriteString("\n" + finishBtn + "  " + dimStyle.Render("or Esc/q to exit without logging"))

			finishCard := lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(greenColor).
				Padding(0, 2).
				Width(rightWidth - 4).
				Render(finishBuilder.String())
			rightBuilder.WriteString(finishCard)
		}
	}

	rightPane := lipgloss.NewStyle().
		Width(rightWidth).
		Height(bodyHeight).
		Padding(0, 1).
		Render(rightBuilder.String())

	body := lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)

	// Bottom status bar with controls
	statusHelp := " space/→/l:next step  ←/h:prev step  j/k:select ing  x:check ing  f:finish  t:log checkbox  1-5:rate  m:note  s:speak  v:voice  q/esc:exit "
	statusBar := statusStyle.Width(w).Render(statusHelp)

	return header + "\n" + body + "\n" + statusBar
}

// RunCookingWizard launches a standalone Bubble Tea program directly in the
// Cooking Assistant Wizard for `item` and `rec`. Used by `stash cook <id>` and
// `Ctrl-K` inside `stash find`.
func RunCookingWizard(s store.Store, item *model.Item, rec *model.RecipeData) error {
	globalKeepAwake.acquire()
	defer globalKeepAwake.release()
	defer globalSpeech.stop()
	m := Model{
		store:      s,
		activeView: viewCookingWizard,
		cooking:    newCookingState(item, rec, true),
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	globalSpeech.stop()
	globalKeepAwake.release()
	return err
}
