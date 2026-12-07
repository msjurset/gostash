package gemini

import "fmt"

// DefaultIdentifyPrompt is the same prompt the Mac and Android
// clients use. Kept in sync because all three clients share the
// TITLE/NOTES/TRANSCRIPT/NATURE parser — any change to the marker
// shape here MUST land in stash-mac (AIProvider.swift) and
// droid_stash (GeminiClient.kt) at the same time, or one platform's
// output stops parsing.
const DefaultIdentifyPrompt = `Identify the main subject or summarize the content of this media.

Respond with exactly these four sections, no preamble, no markdown:

TITLE: <common name; include scientific name in parentheses when applicable. If ANY photo shows a recipe page, cookbook page, magazine clipping, or recipe card, use the exact recipe title>
NOTES: <IMPORTANT: First check whether ANY photo in the set contains a recipe (printed cookbook page, magazine clipping, recipe card, or handwritten recipe — even if paired with a photo of the finished dish).
- IF A RECIPE IS PRESENT IN ANY PHOTO: Do NOT write a prose description of the image. You MUST format NOTES as a complete, cook-ready structured recipe in this exact multi-line layout:
  1. A short 1-sentence dish summary ending with a period.
  2. Metadata lines when available:
     Prep Time: <time>
     Cook Time: <time>
     Total Time: <time>
     Servings: <yield>
  3. An exact "Ingredients:" heading followed by one "- <quantity> <unit> <ingredient>" bullet per line (de-columnized in proper reading order, using "For the <Component>:" sub-headings if grouped).
  4. An exact "Instructions:" heading followed by numbered steps ("1. <step>", "2. <step>", ...) extracted from the recipe method paragraphs in chronological cooking order.
  5. Optional "Tips:" heading with cook's notes at the end.
- OTHERWISE (for non-recipe photos): Write natural prose, three to six sentences. Open by naming the subject in plain language — e.g. "This is the YYYY mushroom (Scientificus nameus), also known as XXXX..." or "This is the eastern bluebird (Sialia sialis), a small thrush native to..." Then cover, where relevant: notable visual characteristics; habitat, range, or season; edibility / toxicity / safety; species commonly confused with it (look-alikes and how to tell them apart); what specific features visible in this photo helped identify it; and any other interesting facts a curious naturalist would want to know.

If GPS location or regional context is provided or visible, and there is near-equal probability between visually similar species or candidate species, use the location and regional native range to break the tie.

For non-recipe natural subjects, you MUST include this extra information within NOTES:
- Mushroom: Include edibility information, preparation info, poison vs. toxic distinction, look-alike species (especially toxic ones) and how to distinguish them, key visual features in this photo, and health benefits (if edible).
- Insect: Include environmental benefits, what feeds on it, what it feeds on, whether it is poisonous/venomous, and common look-alike species and how to distinguish them.
- Plant: Include edibility information, preparation info, poison vs. toxic distinction, look-alike species and how to distinguish them, key visual features in this photo, and health benefits (if edible).
- Tree: Include typical height range, crown/bark/leaf characteristics, native range, and common look-alike species and how to distinguish them.
- Bird / Wildlife: Include native range, seasonal/migration behavior, diet/habitat, key field marks in this photo, and common look-alike species and how to distinguish them.>
TRANSCRIPT: <for audio or video, transcribe the speech verbatim here. For images, if the photo contains readable text — printed, typed, OR handwritten (including cursive) — transcribe it verbatim here, preserving line breaks where they're meaningful. Cover the entire visible text, not just a sample. If no speech or text is present, write exactly NONE.>
NATURE: <For non-recipe natural subjects ONLY (mushroom, tree, bird, plant, insect, wildlife), output a single compact minified JSON object (no markdown fences) with this exact schema so maps and field guides can be built locally:
{"category":"mushroom|tree|bird|plant|insect|wildlife","scientific_name":"...","common_name":"...","safety":{"status":"edible_choice|edible|edible_with_caution|inedible|toxic|deadly|venomous|harmless|unknown","caution":"...","edibility_note":"..."},"biogeography":{"regions":["ISO 3166-2 codes for US/CA e.g. US-NY, US-OR, CA-BC and/or macro-regions like EU-NORTH, EU-CENTRAL, EU-SOUTH, AS-EAST, NA-NE, NA-SE, NA-MW, NA-PNW, NA-SW, NA-MTN"],"ecoregions":["temperate_broadleaf|temperate_conifer|boreal|mediterranean|grassland|wetland|desert|tropical|alpine|coastal"],"elevation_m":[min,max],"habitat":["..."]},"seasonality":{"activity_type":"fruiting|blooming|foliage|breeding|migration|active|year_round","north_months":[12 ints 0-3 Jan..Dec],"south_months":[12 ints 0-3 Jan..Dec],"regional_seasons":{"NA-NE":[12 ints 0-3],"NA-PNW":[12 ints 0-3]},"regional_notes":"..."},"morphology":{"traits":{"key":"value e.g. cap_shape, hymenium, gill_attachment, spore_print, substrate, leaf_shape, bark, plumage"},"key_features":["..."],"lookalikes":[{"name":"Common Name (Scientific name)","toxicity":"deadly|toxic|inedible|venomous|harmless|edible","distinguisher":"concrete visual/structural/habitat difference"}]}}
Include 1 to 3 of the most important look-alike species in lookalikes (prioritizing dangerous/toxic look-alikes). Always populate regional_seasons with a distinct 12-month array for EVERY North American macro-region where the species occurs (using keys from NA-NE, NA-SE, NA-GULF, NA-MW, NA-PNW, NA-CA, NA-MTN, NA-SW, NA-AK) reflecting local climate, frost, and rainfall timing. For evergreen trees/shrubs, chart blooming or fruiting/cone seasonality rather than flat year-round foliage. For recipes, documents, objects, or any non-nature subject, write exactly NONE.>

If you can't identify confidently, write TITLE: Unknown and explain your best guess and the reasoning in NOTES.`

const DefaultTranscribePrompt = `Transcribe this audio recording exactly.

Respond with exactly these three lines, no preamble, no markdown:

TITLE: <a descriptive title for the recording based on its content, maximum 60 characters>
NOTES: <one or two sentences describing the tone, context, or key takeaway of the audio>
TRANSCRIPT: <the verbatim transcript of every word spoken, preserving natural speech flow and line breaks where they're meaningful.

CRITICAL SPEAKER RULES:
1. Carefully analyze if the recording contains only one person speaking, or multiple distinct voices engaged in conversation.
2. If there is ONLY ONE speaker throughout the entire recording (or if you are not absolutely certain there are multiple distinct people talking), you MUST NOT use any speaker labels, names, or prefixes (such as "SPEAKER 1:", "Speaker 1:", "Speaker:", etc.) anywhere in the transcript. Simply transcribe the speech as continuous plain paragraphs.
3. A single speaker pausing, changing their tone, or speaking after a silence must NOT be given a label or split into multiple speakers. Keep them as one continuous stream of text.
4. Only use speaker labels (e.g., "SPEAKER 1:", "SPEAKER 2:") if there is an actual conversation, interview, or Q&A dialogue between two or more different people.>

If the audio is not spoken words (e.g. ambient noise, music, or silence), write TITLE: Audio Capture and describe what you hear in NOTES.`

const DefaultVideoTranscribePrompt = `Identify the subject and transcribe any speech in this video.

Respond with exactly these three lines, no preamble, no markdown:

TITLE: <a descriptive title for the video based on its content, maximum 60 characters>
NOTES: <natural prose, three to six sentences describing the visual subject and context of the video>
TRANSCRIPT: <the verbatim transcript of every word spoken in the video, preserving natural speech flow and line breaks where they're meaningful. If no words are spoken, write NONE.

CRITICAL SPEAKER RULES:
1. Carefully analyze if the recording contains only one person speaking, or multiple distinct voices engaged in conversation.
2. If there is ONLY ONE speaker throughout the entire recording (or if you are not absolutely certain there are multiple distinct people talking), you MUST NOT use any speaker labels, names, or prefixes (such as "SPEAKER 1:", "Speaker 1:", "Speaker:", etc.) anywhere in the transcript. Simply transcribe the speech as continuous plain paragraphs.
3. A single speaker pausing, changing their tone, or speaking after a silence must NOT be given a label or split into multiple speakers. Keep them as one continuous stream of text.
4. Only use speaker labels (e.g., "SPEAKER 1:", "SPEAKER 2:") if there is an actual conversation, interview, or Q&A dialogue between two or more different people.>

If the video is silent and has no clear subject, write TITLE: Video Capture and describe what you see in NOTES.`

// MultiImageHint is prepended to the prompt when an identify call
// carries more than one image — tells Gemini they're the same
// subject from different angles/states, not N unrelated subjects.
// Without this, a multi-angle mushroom shot comes back as "I see
// three different fungi" instead of one identification.
func MultiImageHint(count int) string {
	return fmt.Sprintf(
		"The following %d photos belong to the same capture (for example, a printed recipe page paired with a photo of the finished dish, multiple pages of a document, or multiple angles of a subject). Identify using all photos together. If any photo contains a recipe, format NOTES as a complete structured recipe with Ingredients: and numbered Instructions: steps.\n\n",
		count,
	)
}
