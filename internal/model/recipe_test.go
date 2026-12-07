package model

import (
	"strings"
	"testing"
)

func TestMatchedIngredientIndices(t *testing.T) {
	ingredients := []string{
		"4 duck legs",
		"1 tbsp kosher salt",
		"2 cups all-purpose flour",
		"1/4 cup granulated sugar",
		"2 tsp baking powder",
		"2 large eggs",
	}

	steps := []string{
		"Pat the duck legs dry with paper towels and season generously with salt.",
		"Whisk together the flour, sugar, and baking powder in a large bowl.",
		"Beat each egg lightly before folding into the batter.",
	}

	tests := []struct {
		name    string
		stepIdx int
		want    []int
	}{
		{
			name:    "matches multi-word and single-word culinary nouns",
			stepIdx: 0,
			want:    []int{0, 1},
		},
		{
			name:    "matches dry ingredients cluster cleanly",
			stepIdx: 1,
			want:    []int{2, 3, 4},
		},
		{
			name:    "matches singular/plural stem of eggs",
			stepIdx: 2,
			want:    []int{5},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MatchedIngredientIndices(tc.stepIdx, steps, ingredients)
			for _, w := range tc.want {
				if !got[w] {
					t.Errorf("expected ingredient index %d (%s) to match step %q, got %v", w, ingredients[w], steps[tc.stepIdx], got)
				}
			}
			if len(got) != len(tc.want) {
				t.Errorf("expected %d matched ingredients %v, got %v", len(tc.want), tc.want, got)
			}
		})
	}

	chiliIngredients := []string{
		"2 large sweet potatoes",
		"1 whole head garlic",
		"2 poblano peppers",
		"2 tablespoons canola oil, divided",
		"1 pound uncooked Mexican chorizo",
		"1 white onion, diced small",
		"1 tablespoon cumin",
		"1 teaspoon smoked paprika",
		"1/4 teaspoon cinnamon",
		"2 cups chicken stock",
	}
	chiliSteps := []string{
		"Preheat the oven to 400°F. Line a baking sheet with foil.",
		"Cut the papery top off of the head of garlic to expose the cloves. Place the garlic, sweet potatoes, and poblano peppers on the baking sheet and drizzle with 1 tablespoon oil.",
		"Meanwhile, heat the remaining oil in a large pot over medium-high heat. Remove the chorizo from its casing and cook until browned.",
		"Add the onion to the skillet and saute until translucent. Stir in the spices and cook for 1 minute. Pour in the chicken stock and bring to a boil.",
	}
	gotChili := MatchedIngredientIndices(3, chiliSteps, chiliIngredients)
	for _, wantIdx := range []int{5, 6, 7, 8, 9} {
		if !gotChili[wantIdx] {
			t.Errorf("expected chili step 4 to match index %d (%s), got %v", wantIdx, chiliIngredients[wantIdx], gotChili)
		}
	}

	stewIngredients := []string{
		"2 pounds Beef Chuck Roast (cut into 2-inch chunks, excess fat removed)",
		"1 teaspoon Kosher Salt",
		"½ teaspoon Coarsely Ground Black Pepper",
		"2 tablespoons Gluten-free All-Purpose Flour (or Whole Wheat for non-gluten)",
		"2 tablespoons Olive Oil (or avocado oil)",
		"½ Yellow Onion (Chopped Large)",
		"4 Garlic Cloves (minced)",
		"1 Large Carrot (or two small-medium, cut into 2-inch chunks)",
		"2 Yukon Gold Potatoes (diced into 2-inch pieces)",
		"2 Cups Beef Broth (see note)",
		"¼ Cup Tomato Paste",
		"1 tablespoon Worcestershire Sauce",
		"1 Bay Leaves",
		"2 teaspoons Fresh Thyme Leaves (to garnish)",
	}
	stewSteps := []string{
		"Preheat oven to 325° F.",
		"Season the 2 pounds Beef Chuck Roast (cut into chunks) on all sides with 1 teaspoon Kosher Salt and ½ teaspoon Coarsely Ground Black Pepper. Sprinkle the 2 tablespoons Gluten-free All-Purpose Flour over and toss the seasoned beef to coat it on all sides",
		"Heat the 2 tablespoons Olive Oil in a large Dutch oven (8-quart Dutch oven) over medium heat. Brown the beef in batches, on all sides, for 3-4 minutes per batch. Don't worry about cooking the beef all the way through at this stage. Transfer the browned beef to a plate and set aside.",
		"Add the ½ Yellow Onion (chopped), 4 Garlic Cloves (minced), and 1 Large Carrot (chopped) to the pot and cook for 5 minutes.",
		"Add the 2 Yukon Gold Potatoes (chopped), 2 Cups Beef Broth, ¼ Cup Tomato Paste, 1 Bay Leaves, 2 teaspoons Fresh Thyme Leaves, and 1 tablespoon Worcestershire Sauce, and use a wooden spoon to scrape the browned bits from the bottom of the pot.",
		"Bring the mixture to a simmer, stirring, and return the beef to the pot. Cover the Dutch oven, and transfer to the preheated oven",
		"Cook the stew for 2-2.5 hours, or until the beef is very tender. Remove the bay leaf. Taste the stew and season with additional salt and pepper, if necessary. Serve warm.",
	}
	stewExpected := map[int][]int{
		0: {},
		1: {0, 1, 2, 3},
		2: {4},
		3: {5, 6, 7},
		4: {8, 9, 10, 11, 12, 13},
		5: {},
		6: {},
	}
	for sIdx, want := range stewExpected {
		got := MatchedIngredientIndices(sIdx, stewSteps, stewIngredients)
		if len(got) != len(want) {
			t.Errorf("stew step %d: expected %v, got %v", sIdx+1, want, got)
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("stew step %d: missing expected ingredient %d (%s), got %v", sIdx+1, w, stewIngredients[w], got)
			}
		}
	}
}

func TestExtractRecipeFromHTMLAndFormatCard(t *testing.T) {
	rawHTML := `<!doctype html><html><head>
<script type="application/ld+json">
{
  "@context": "https://schema.org",
  "@type": "Recipe",
  "name": "Simple Hand Tossed Pizza Dough",
  "prepTime": "PT15M",
  "cookTime": "PT15M",
  "recipeYield": "2 pizzas",
  "recipeIngredient": [
    "1 1/2 cups warm water",
    "2 tsp active dry yeast",
    "3 1/2 cups bread flour"
  ],
  "recipeInstructions": [
    {"@type": "HowToStep", "text": "Dissolve the yeast in warm water and let bloom for 5 minutes."},
    {"@type": "HowToStep", "text": "Mix in the bread flour and knead until smooth."}
  ]
}
</script></head><body></body></html>`

	rec := ExtractRecipeFromHTML(rawHTML, "https://example.com/pizza", "Fallback Title")
	if rec == nil {
		t.Fatalf("expected non-nil RecipeData")
	}
	if rec.Title != "Simple Hand Tossed Pizza Dough" {
		t.Errorf("unexpected title: %q", rec.Title)
	}
	if rec.PrepTime != "15 min" || rec.CookTime != "15 min" {
		t.Errorf("unexpected times: prep=%q cook=%q", rec.PrepTime, rec.CookTime)
	}
	if len(rec.Ingredients) != 3 || len(rec.Instructions) != 2 {
		t.Fatalf("unexpected counts: %d ingredients, %d instructions", len(rec.Ingredients), len(rec.Instructions))
	}

	card := rec.FormatRecipeCardANSI(76)
	if !strings.Contains(card, "RECIPE CARD") || !strings.Contains(card, "Simple Hand Tossed Pizza Dough") {
		t.Errorf("card missing expected header: %s", card)
	}
}

func TestExtractRecipeFromTextConversationalAndHeaderless(t *testing.T) {
	jalapenoText := `Jalapeño Chicken Salad recipe for lunch

A bright, spicy Jalapeño Chicken Salad makes a quick, flavorful lunch — ready in minutes with cooked chicken, fresh jalapeño, crunchy vegetables, and a creamy dressing.

Ingredients (shopper-friendly list)
• 2 cups cooked chicken, shredded or diced
• 1–2 fresh jalapeños, seeded and finely chopped (adjust to taste)
• 1/2 cup mayonnaise or Greek yogurt (for a lighter option)
• 1/4 cup finely chopped celery or cucumber for crunch
• 2 tablespoons chopped red onion or green onion
• 1 tablespoon fresh lime juice or lemon juice
• Salt and black pepper to taste
• Optional: chopped cilantro, a pinch of cumin, diced avocado, or a drizzle of honey for balance

Quick method
1. Combine the cooked chicken, chopped jalapeño, celery (or cucumber), and onion in a bowl.
2. In a small bowl mix mayonnaise (or yogurt) with lime juice, salt, and pepper. Stir in optional cilantro or spices if using.
3. Toss dressing with the chicken mixture until evenly coated. Taste and adjust seasoning or jalapeño heat.
4. Serve immediately on bread, in a wrap, over greens, or refrigerate for up to 3 days.

Serving ideas
• Classic sandwich: pile between toasted bread with lettuce and tomato.

Tips and variations
• Heat control: leave seeds in the jalapeño for more heat.`

	rec := ExtractRecipeFromText(jalapenoText, "Jalapeño Chicken Salad", "")
	if rec == nil {
		t.Fatalf("expected non-nil recipe from conversational snippet")
	}
	if len(rec.Ingredients) != 8 {
		t.Errorf("expected 8 ingredients, got %d: %+v", len(rec.Ingredients), rec.Ingredients)
	}
	if len(rec.Instructions) != 4 {
		t.Errorf("expected 4 instructions (stopping before Serving ideas), got %d: %+v", len(rec.Instructions), rec.Instructions)
	}

	headerlessTikTok := `Easy 3-ingredient garlic butter pasta! #tiktokfood #recipes
- 2 cups cooked spaghetti
- 3 tbsp unsalted butter
- 4 cloves garlic, minced
- Salt and black pepper to taste
1. Melt the butter in a skillet over medium heat and sauté the garlic for 1 minute.
2. Toss in the cooked spaghetti with a splash of pasta water and season with salt and pepper.`

	rec2 := ExtractRecipeFromText(headerlessTikTok, "Garlic Butter Pasta", "https://www.tiktok.com/@chef/video/123")
	if rec2 == nil {
		t.Fatalf("expected non-nil recipe from headerless video notes")
	}
	if len(rec2.Ingredients) != 4 || len(rec2.Instructions) != 2 {
		t.Errorf("unexpected headerless counts: %d ingredients, %d instructions", len(rec2.Ingredients), len(rec2.Instructions))
	}

	jalapenoIngs := []string{
		"2 cups cooked chicken, shredded or diced",
		"1–2 fresh jalapeños, seeded and finely chopped (adjust to taste)",
		"1/2 cup pickled veg, chopped (cucumber and carrots--pickle relish works too)",
		"1/2 cup mayonnaise or Greek yogurt (for a lighter option)",
		"1/4 cup finely chopped celery or cucumber for crunch",
		"3 eggs, yokes removed, chopped.",
		"1/2 tsp onion powder",
		"Salt and black pepper to taste",
		"1 tablespoon fresh lime juice or lemon juice",
		"bunch of cilantro (chopped)",
		"a pinch of cumin",
		"1-2 diced avocado",
		"a drizzle of honey for balance",
	}
	jalapenoSteps := []string{
		"Combine the cooked chicken, chopped jalapeño, pickles (and/or relish), celery (or cucumber), and eggs in a bowl. Stir in optional avacados if using.",
		"In a small bowl mix mayonnaise (or yogurt) with onion powder, salt, and pepper. Stir in optional cilantro, lime juice, honey, or spices if using.",
		"Toss dressing with the chicken mixture until evenly coated. Taste and adjust seasoning or jalapeño heat.",
		"Serve immediately on bread, in a wrap, over greens, or refrigerate for up to 3 days.",
	}
	gotStep1 := MatchedIngredientIndices(0, jalapenoSteps, jalapenoIngs)
	for _, wantIdx := range []int{0, 1, 2, 4, 5, 11} {
		if !gotStep1[wantIdx] {
			t.Errorf("jalapeno step 1 missing expected ingredient %d (%s), got %v", wantIdx, jalapenoIngs[wantIdx], gotStep1)
		}
	}
	gotStep2 := MatchedIngredientIndices(1, jalapenoSteps, jalapenoIngs)
	for _, wantIdx := range []int{3, 6, 7, 8, 9, 10, 12} {
		if !gotStep2[wantIdx] {
			t.Errorf("jalapeno step 2 missing expected ingredient %d (%s), got %v", wantIdx, jalapenoIngs[wantIdx], gotStep2)
		}
	}
}

func TestRecipeLogCookAndFormatCard(t *testing.T) {
	rec := &RecipeData{
		Title: "Lemon Pasta",
		Ingredients: []RecipeIngredient{
			{Text: "1 lb spaghetti"},
			{Text: "2 lemons"},
		},
		Instructions: []RecipeInstruction{
			{StepNumber: 1, Text: "Boil pasta and toss with lemon juice."},
		},
	}

	ts, ok := ParseCookTime("2026-04-12T18:30:00Z")
	if !ok {
		t.Fatalf("expected ParseCookTime to succeed")
	}
	rec.LogCook(ts, 5, "Doubled the lemon zest")

	if len(rec.CookHistory) != 1 {
		t.Fatalf("expected 1 cook entry, got %d", len(rec.CookHistory))
	}
	if rec.CookHistory[0].Rating != 5 {
		t.Errorf("expected rating 5, got %d", rec.CookHistory[0].Rating)
	}
	if rec.CookHistory[0].Note != "Doubled the lemon zest" {
		t.Errorf("unexpected note: %q", rec.CookHistory[0].Note)
	}
	if got := FormatCookStars(5); got != "★★★★★" {
		t.Errorf("expected 5 stars, got %q", got)
	}

	card := rec.FormatRecipeCardANSI(80)
	if !strings.Contains(card, "COOK LOG (1)") {
		t.Errorf("expected COOK LOG section in formatted card, got:\n%s", card)
	}
	if !strings.Contains(card, "Doubled the lemon zest") {
		t.Errorf("expected cook note in formatted card, got:\n%s", card)
	}
}

func TestExtractRecipeFromTextDoesNotTreatParentheticalCanIngredientsAsSteps(t *testing.T) {
	// Cookbook layout where prose cooking method precedes an INGREDIENTS section
	// containing parenthetical package sizes like "1 (15-ounce) can" and whole-number counts.
	cookbookOCR := `ARKHAN THE CRUEL'S FLAME-ROASTED HALFLING CHILI
SERVES 4 TO 6
In a small bowl, mix together the cocoa powder, chili powder, cinnamon, oregano, cumin, allspice, cloves, cayenne, ½ teaspoon salt, and ½ teaspoon pepper. Set aside.
In a blender or food processor, purée half the kidney beans with about ½ cup of the broth until smooth and set aside.
INGREDIENTS
½ cup unsweetened cocoa powder
1½ tablespoons chili powder
1 (15-ounce) can dark red kidney beans, undrained and rinsed
2 cups low-sodium chicken broth, divided
4 slices bacon
1 yellow onion, finely chopped
5 garlic cloves, finely chopped
1 (15-ounce) can tomato pureé
2 tablespoons thick and rich tomato paste
2 pounds ground turkey (or ground beef, pork, venison)
1 tablespoon cider vinegar`

	rec := ExtractRecipeFromText(cookbookOCR, "Arkhan Chili", "")
	if rec != nil {
		t.Fatalf("expected nil from deterministic parser when no numbered instructions exist (so AI fallback runs), got %d instructions: %+v", len(rec.Instructions), rec.Instructions)
	}
}

func TestExtractRecipeFromTextJoinsMultilineCookbookIngredientsAndSteps(t *testing.T) {
	sconesOCR := `WHOLE-WHEAT MOLASSES SCONES
Serve these scones warm or cold, split, and topped with crème fraîche
or thick cream and "Dumbledor" Blueberry and Honey Jelly (page 117)
or Spiced Plum Jelly (page 120). They are best eaten on the day they
are made.
MAKES FOURTEEN
PREP AND COOK 30 MINUTES
INGREDIENTS
3 cups whole-wheat bread flour plus
extra for dusting and sprinkling
(optional)
¼ cup butter, diced
About ¼ cup light brown sugar
3 teaspoons baking powder
½ cup plain yogurt
2 tablespoons blackstrap molasses
1 egg, beaten
1 Put the flour in a mixing bowl or a food
processor. Add the butter and rub in with
your fingertips or process until the mixture
resembles fine bread crumbs. Stir in the sugar
and baking powder.
2 Stir the baking soda into the yogurt, then
add to the flour mixture with the blackstrap
molasses. Gradually mix in enough of the
beaten egg to form a soft but not sticky
dough.
3 Knead lightly, then roll out on a lightly
floured surface until ¾-inch thick. Working
quickly, cut out 2-inch circles using a plain
cookie cutter. Transfer to a greased baking
sheet. Re-knead the trimmings and continue
rolling and stamping out until all the mixture
has been used.
4 Add to the baking sheet and sprinkle the
tops with a little extra flour or leave plain,
if desired. Bake in a preheated oven, 425°F,
for 6 to 8 minutes until well risen and
browned.`

	rec := ExtractRecipeFromText(sconesOCR, "WHOLE-WHEAT MOLASSES SCONES", "")
	if rec == nil {
		t.Fatalf("expected non-nil recipe from multiline cookbook OCR")
	}
	if len(rec.Ingredients) != 7 {
		t.Fatalf("expected 7 ingredients, got %d: %+v", len(rec.Ingredients), rec.Ingredients)
	}
	wantFirstIng := "3 cups whole-wheat bread flour plus extra for dusting and sprinkling (optional)"
	if rec.Ingredients[0].Text != wantFirstIng {
		t.Errorf("expected first ingredient %q, got %q", wantFirstIng, rec.Ingredients[0].Text)
	}
	if rec.Ingredients[6].Text != "1 egg, beaten" {
		t.Errorf("expected 7th ingredient %q, got %q", "1 egg, beaten", rec.Ingredients[6].Text)
	}
	if len(rec.Instructions) != 4 {
		t.Fatalf("expected 4 instructions, got %d: %+v", len(rec.Instructions), rec.Instructions)
	}
	if !strings.HasPrefix(rec.Instructions[0].Text, "Put the flour in a mixing bowl or a food processor.") ||
		!strings.HasSuffix(rec.Instructions[0].Text, "Stir in the sugar and baking powder.") {
		t.Errorf("unexpected step 1 text: %q", rec.Instructions[0].Text)
	}
	if !strings.HasSuffix(rec.Instructions[3].Text, "until well risen and browned.") {
		t.Errorf("unexpected step 4 text: %q", rec.Instructions[3].Text)
	}
}

func TestExtractRecipeFromHTMLBackfillsDOMIngredientSections(t *testing.T) {
	tests := []struct {
		name         string
		rawHTML      string
		wantSections []string
	}{
		{
			name: "WPRM groups with instruction group boundary",
			rawHTML: `<html><head><script type="application/ld+json">{
				"@context": "https://schema.org",
				"@type": "Recipe",
				"name": "Pork Medallions",
				"recipeIngredient": [
					"1 pork tenderloin",
					"3 tablespoons flour",
					"12 ounces mushrooms",
					"1 shallot, minced"
				],
				"recipeInstructions": ["Sear pork and make gravy."]
			}</script></head><body>
				<div class="wprm-recipe-ingredients-container">
					<div class="wprm-recipe-ingredient-group">
						<h4 class="wprm-recipe-group-name">PORK</h4>
						<ul>
							<li class="wprm-recipe-ingredient"><div></div><span>1</span> pork tenderloin</li>
							<li class="wprm-recipe-ingredient">3 tablespoons flour</li>
						</ul>
					</div>
					<div class="wprm-recipe-ingredient-group">
						<h4 class="wprm-recipe-group-name">MUSHROOM GRAVY</h4>
						<ul>
							<li class="wprm-recipe-ingredient">12 ounces mushrooms</li>
							<li class="wprm-recipe-ingredient">1 shallot, minced</li>
						</ul>
					</div>
				</div>
				<div class="wprm-recipe-instructions-container">
					<div class="wprm-recipe-instruction-group">
						<h4 class="wprm-recipe-group-name">COOK</h4>
					</div>
				</div>
			</body></html>`,
			wantSections: []string{"PORK", "PORK", "MUSHROOM GRAVY", "MUSHROOM GRAVY"},
		},
		{
			name: "Tasty Recipes headings and p strong",
			rawHTML: `<html><head><script type="application/ld+json">{
				"@context": "https://schema.org",
				"@type": "Recipe",
				"name": "Peanut Noodles",
				"recipeIngredient": [
					"8 oz rice noodles",
					"2 cups cabbage",
					"1/2 cup peanut butter",
					"2 tbsp soy sauce"
				],
				"recipeInstructions": ["Cook noodles and toss."]
			}</script></head><body>
				<div class="tasty-recipes-ingredients">
					<h3>Ingredients</h3>
					<div class="tasty-recipes-ingredients-body">
						<h4>For the Noodles:</h4>
						<ul><li>8 oz rice noodles</li><li>2 cups cabbage</li></ul>
						<p><strong>Peanut Sauce</strong></p>
						<ul><li>1/2 cup peanut butter</li><li>2 tbsp soy sauce</li></ul>
					</div>
				</div>
			</body></html>`,
			wantSections: []string{"For the Noodles", "For the Noodles", "Peanut Sauce", "Peanut Sauce"},
		},
		{
			name: "Unrelated DOM recipe does not corrupt JSON-LD",
			rawHTML: `<html><head><script type="application/ld+json">{
				"@context": "https://schema.org",
				"@type": "Recipe",
				"name": "Chocolate Cake",
				"recipeIngredient": ["2 cups flour", "1 cup cocoa", "2 cups sugar"],
				"recipeInstructions": ["Bake."]
			}</script></head><body>
				<div class="wprm-recipe-ingredient-group">
					<h4 class="wprm-recipe-group-name">SALSA</h4>
					<ul>
						<li class="wprm-recipe-ingredient">4 roma tomatoes</li>
						<li class="wprm-recipe-ingredient">1 jalapeno</li>
						<li class="wprm-recipe-ingredient">1/2 red onion</li>
					</ul>
				</div>
			</body></html>`,
			wantSections: []string{"", "", ""},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := ExtractRecipeFromHTML(tc.rawHTML, "https://example.com/recipe", "Fallback")
			if rec == nil {
				t.Fatalf("expected non-nil recipe")
			}
			if len(rec.Ingredients) != len(tc.wantSections) {
				t.Fatalf("got %d ingredients, want %d", len(rec.Ingredients), len(tc.wantSections))
			}
			for i, want := range tc.wantSections {
				if rec.Ingredients[i].Section != want {
					t.Errorf("ingredient[%d] (%q) section = %q, want %q", i, rec.Ingredients[i].Text, rec.Ingredients[i].Section, want)
				}
			}
		})
	}
}



