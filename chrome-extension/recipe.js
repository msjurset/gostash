// Stash Recipe Card & Cooking Assistant Wizard (Chrome Extension)

let currentRecipe = null;
let currentRecipeItemId = null;
let currentMode = "card"; // "card" | "cook"
let currentStepIndex = 0;
const checkedIngredients = new Set();
let cookingVoiceURI = "default";
let cookingAutoSpeak = false;
let isSpeakingStep = false;
let activeWakeLock = null;
let logCookedEnabled = true;
let pendingCookRating = 0;
let pendingCookNote = "";

function sendNativeMessageFromPage(payload) {
  return new Promise((resolve, reject) => {
    if (typeof chrome === "undefined" || !chrome.runtime || typeof chrome.runtime.sendMessage !== "function") {
      reject(new Error("Chrome runtime unavailable"));
      return;
    }
    chrome.runtime.sendMessage({ type: "native", payload }, (response) => {
      if (chrome.runtime.lastError) {
        reject(new Error(chrome.runtime.lastError.message));
      } else {
        resolve(response);
      }
    });
  });
}

async function checkAndSetupStashButton() {
  if (typeof document === "undefined") return;
  const stashBtn = document.getElementById("stash-recipe-btn");
  if (!stashBtn || !currentRecipe) return;

  // If we already know this recipe has been stashed, keep the button hidden.
  if (currentRecipeItemId) {
    stashBtn.classList.add("hidden");
    return;
  }

  // If the recipe has a sourceUrl, check with the native host whether it is already in the stash.
  if (currentRecipe.sourceUrl) {
    try {
      const resp = await sendNativeMessageFromPage({
        action: "check_url",
        url: currentRecipe.sourceUrl,
      });
      if (resp && resp.ok && resp.exists) {
        currentRecipeItemId = (resp.item && resp.item.id) || "stashed";
        try {
          if (chrome && chrome.storage && chrome.storage.local) {
            await chrome.storage.local.set({ stashActiveRecipeItemId: currentRecipeItemId });
          }
        } catch {}
        // Ensure structured recipe metadata is attached if the URL was stashed earlier without it.
        if (resp.item && resp.item.id) {
          let hasRecipeMeta = false;
          try {
            const meta = typeof resp.item.metadata === "string"
              ? JSON.parse(resp.item.metadata)
              : resp.item.metadata;
            hasRecipeMeta = Boolean(meta && meta.recipe);
          } catch {}
          if (!hasRecipeMeta) {
            sendNativeMessageFromPage({
              action: "save_recipe",
              item_id: resp.item.id,
              recipe: currentRecipe,
              tags: ["recipe"],
            }).catch(() => {});
          }
        }
        stashBtn.classList.add("hidden");
        return;
      }
    } catch {
      // If check_url fails or isn't reachable, fall through and show the button so the user can try stashing.
    }
  }

  // Recipe is not yet in the stash — display the top-right "+ Stash Recipe" button.
  stashBtn.textContent = "+ Stash Recipe";
  stashBtn.disabled = false;
  stashBtn.classList.remove("hidden");
}

async function stashCurrentRecipe() {
  const stashBtn = document.getElementById("stash-recipe-btn");
  if (!stashBtn || !currentRecipe || currentRecipeItemId) return;

  stashBtn.disabled = true;
  stashBtn.textContent = "Stashing…";

  const payload = currentRecipe.sourceUrl
    ? {
        action: "stash_url",
        url: currentRecipe.sourceUrl,
        title: currentRecipe.title || "Recipe",
        tags: ["recipe"],
        recipe: currentRecipe,
      }
    : {
        action: "stash_text",
        text: formatRecipeMarkdown(currentRecipe),
        title: currentRecipe.title || "Recipe",
        tags: ["recipe"],
        recipe: currentRecipe,
      };

  try {
    const resp = await sendNativeMessageFromPage(payload);
    if (resp && resp.ok) {
      currentRecipeItemId = (resp.item && resp.item.id) || "stashed";
      try {
        if (chrome && chrome.storage && chrome.storage.local) {
          await chrome.storage.local.set({ stashActiveRecipeItemId: currentRecipeItemId });
        }
      } catch {}
      stashBtn.classList.add("hidden");
      showToast("Recipe stashed!");
    } else {
      stashBtn.disabled = false;
      stashBtn.textContent = "+ Stash Recipe";
      showToast((resp && resp.error) || "Failed to stash recipe");
    }
  } catch (err) {
    stashBtn.disabled = false;
    stashBtn.textContent = "+ Stash Recipe";
    showToast(err.message || "Failed to stash recipe");
  }
}

async function acquireCookingEnvironment() {
  // 1. Prevent display sleep via both extension chrome.power ("display") and Screen Wake Lock API
  try {
    if (typeof chrome !== "undefined" && chrome.power && typeof chrome.power.requestKeepAwake === "function") {
      chrome.power.requestKeepAwake("display");
    }
  } catch {}

  try {
    if (typeof navigator !== "undefined" && navigator.wakeLock && typeof navigator.wakeLock.request === "function") {
      if (!activeWakeLock) {
        activeWakeLock = await navigator.wakeLock.request("screen");
        activeWakeLock.addEventListener("release", () => {
          activeWakeLock = null;
        });
      }
    }
  } catch {}

  // 2. Enter full screen via service worker window state ("fullscreen") + DOM requestFullscreen fallback
  try {
    if (typeof chrome !== "undefined" && chrome.runtime && typeof chrome.runtime.sendMessage === "function") {
      chrome.runtime.sendMessage({ type: "set_cooking_session", active: true });
    }
  } catch {}

  try {
    if (
      typeof document !== "undefined" &&
      !document.fullscreenElement &&
      document.documentElement &&
      typeof document.documentElement.requestFullscreen === "function"
    ) {
      await document.documentElement.requestFullscreen();
    }
  } catch {}
}

async function releaseCookingEnvironment() {
  // 1. Release Screen Wake Lock & chrome.power keep-awake
  try {
    if (activeWakeLock) {
      await activeWakeLock.release();
      activeWakeLock = null;
    }
  } catch {
    activeWakeLock = null;
  }

  try {
    if (typeof chrome !== "undefined" && chrome.power && typeof chrome.power.releaseKeepAwake === "function") {
      chrome.power.releaseKeepAwake();
    }
  } catch {}

  // 2. Exit full screen via DOM exitFullscreen + service worker window state restore
  try {
    if (
      typeof document !== "undefined" &&
      document.fullscreenElement &&
      typeof document.exitFullscreen === "function"
    ) {
      await document.exitFullscreen();
    }
  } catch {}

  try {
    if (typeof chrome !== "undefined" && chrome.runtime && typeof chrome.runtime.sendMessage === "function") {
      chrome.runtime.sendMessage({ type: "set_cooking_session", active: false });
    }
  } catch {}
}

function stopSpeakingStep() {
  if (typeof window !== "undefined" && window.speechSynthesis) {
    window.speechSynthesis.cancel();
  }
  isSpeakingStep = false;
  updateWizardSpeechButtons();
}

function resolveWizardVoice() {
  if (typeof window === "undefined" || !window.speechSynthesis) return null;
  const voices = window.speechSynthesis.getVoices();
  if (cookingVoiceURI && cookingVoiceURI !== "default") {
    const found = voices.find(
      (v) => v.voiceURI === cookingVoiceURI || v.name === cookingVoiceURI
    );
    if (found) return found;
  }
  const enVoices = voices.filter((v) => v.lang && v.lang.toLowerCase().startsWith("en"));
  return (
    enVoices.find((v) => /premium|enhanced|natural|ava|samantha|alex/i.test(v.name)) ||
    enVoices.find((v) => v.default) ||
    enVoices[0] ||
    null
  );
}

function speakCurrentWizardStep() {
  if (typeof window === "undefined" || !window.speechSynthesis || !currentRecipe) return;
  const steps = currentRecipe.instructions || [];
  if (currentStepIndex < 0 || currentStepIndex >= steps.length) return;
  const step = steps[currentStepIndex];
  const stepNum = currentStepIndex + 1;

  window.speechSynthesis.cancel();
  const parts = [`Step ${stepNum}.`];
  if (step.title) parts.push(`${step.title}.`);
  parts.push(step.text);

  const utter = new SpeechSynthesisUtterance(parts.join(" "));
  const chosen = resolveWizardVoice();
  if (chosen) utter.voice = chosen;
  utter.onstart = () => {
    isSpeakingStep = true;
    updateWizardSpeechButtons();
  };
  utter.onend = () => {
    isSpeakingStep = false;
    updateWizardSpeechButtons();
  };
  utter.onerror = () => {
    isSpeakingStep = false;
    updateWizardSpeechButtons();
  };
  isSpeakingStep = true;
  updateWizardSpeechButtons();
  window.speechSynthesis.speak(utter);
}

async function toggleSpeakWizardStep() {
  cookingAutoSpeak = !cookingAutoSpeak;
  updateWizardSpeechButtons();
  try {
    if (typeof chrome !== "undefined" && chrome.storage && chrome.storage.local) {
      await chrome.storage.local.set({ cookingAutoSpeak });
    }
    if (typeof chrome !== "undefined" && chrome.storage && chrome.storage.sync) {
      await chrome.storage.sync.set({ cookingAutoSpeak });
    }
  } catch {}
  if (cookingAutoSpeak) {
    speakCurrentWizardStep();
  } else {
    stopSpeakingStep();
  }
}

function updateWizardSpeechButtons() {
  if (typeof document === "undefined") return;
  const speakBtn = document.getElementById("wizard-speak-btn");
  if (speakBtn) {
    speakBtn.textContent = cookingAutoSpeak ? "🔊 Speak" : "🔇 Speak";
    speakBtn.classList.toggle("active", cookingAutoSpeak);
  }
}

function populateWizardVoices() {
  if (typeof document === "undefined" || typeof window === "undefined" || !window.speechSynthesis) {
    return;
  }
  const sel = document.getElementById("wizard-voice-select");
  if (!sel) return;
  const voices = window.speechSynthesis
    .getVoices()
    .filter((v) => !v.lang || v.lang.toLowerCase().startsWith("en"))
    .sort((a, b) => a.name.localeCompare(b.name));

  sel.innerHTML = "";
  const def = document.createElement("option");
  def.value = "default";
  def.textContent = "Default Voice";
  sel.appendChild(def);

  for (const v of voices) {
    const opt = document.createElement("option");
    opt.value = v.voiceURI;
    opt.textContent = v.name;
    sel.appendChild(opt);
  }
  sel.value = voices.some((v) => v.voiceURI === cookingVoiceURI) ? cookingVoiceURI : "default";
}

// --- Smart Culinary & Contiguous-Cluster Ingredient Matcher ---
// Ported 1:1 from StashMac CookingWizardView.swift

const STOP_WORDS = new Set([
  "cup", "cups", "tbsp", "tablespoon", "tablespoons", "tsp", "teaspoon", "teaspoons",
  "oz", "ounce", "ounces", "lb", "lbs", "pound", "pounds", "gram", "grams", "kg", "ml",
  "liter", "liters", "pinch", "dash", "clove", "cloves", "slice", "slices", "can", "cans",
  "package", "packages", "large", "medium", "small", "fresh", "freshly", "dried", "ground",
  "coarse", "coarsely", "chopped", "minced", "diced", "sliced", "warm", "cold", "hot",
  "room", "temperature", "optional", "to", "taste", "and", "or", "of", "the", "a", "an",
  "for", "with", "into", "in", "from", "all", "purpose", "gluten", "free", "non",
  "unsalted", "salted", "extra", "virgin", "active", "dry", "whole", "half", "cut", "peeled",
  "deveined", "melted", "softened", "beaten", "divided", "plus", "more", "about", "each",
  "finely", "roughly", "thinly", "thickly", "cubed", "grated", "shredded", "crushed",
  "packed", "heaping", "level", "scant", "box", "bag", "jar", "bottle", "bunch", "sprig",
  "sprigs", "head", "heads", "stalk", "stalks", "piece", "pieces", "strip", "strips",
  "chunk", "chunks", "leaf", "leaves", "quart", "quarts", "pint", "pints",
  "raw", "cooked", "frozen", "thawed", "rinsed", "drained", "pitted", "seeded", "cored",
  "trimmed", "halved", "quartered", "lengthwise", "crosswise", "inch", "inches",
  "garnish", "serving", "serve", "see", "note", "notes", "lean", "excess", "fat", "removed",
  "uncooked", "boneless", "skinless", "fire", "roasted", "smoked", "one", "two", "three",
  "four", "five", "six", "seven", "eight", "nine", "ten"
]);

function normalizeText(text) {
  if (!text) return "";
  return String(text)
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase();
}

function hasGarnishOrServingRole(normalizedIng) {
  return (
    normalizedIng.includes("garnish") ||
    normalizedIng.includes("to serve") ||
    normalizedIng.includes("for serving") ||
    normalizedIng.includes("for topping")
  );
}

function isDividedIngredientLine(normalizedIng) {
  return (
    normalizedIng.includes("divided") ||
    normalizedIng.includes("plus more") ||
    normalizedIng.includes("reserved") ||
    normalizedIng.includes("or more")
  );
}

function stepHasSplitOrRemainderPhrase(normalizedStep) {
  return (
    normalizedStep.includes("remaining") ||
    normalizedStep.includes("rest of") ||
    normalizedStep.includes("other half") ||
    normalizedStep.includes("second half") ||
    normalizedStep.includes("reserved")
  );
}

function stripEditorialNotes(text) {
  if (!text) return "";
  let result = String(text);
  const strippedParen = result.replace(/\([^)]*\)/g, " ");
  if (/[a-z]/i.test(strippedParen)) {
    result = strippedParen;
  }
  result = result.replace(
    /\b(?:to\s+garnish|for\s+garnish|to\s+serve|for\s+serving|for\s+topping|see\s+note\s*\d*)\b/gi,
    " "
  );
  return result;
}

function tokenizeAlphanumeric(str) {
  if (!str) return [];
  return str.split(/[^a-z0-9]+/i).filter(Boolean);
}

function significantIngredientTokens(ingredientLine) {
  const normalized = stripEditorialNotes(normalizeText(ingredientLine));
  return tokenizeAlphanumeric(normalized).filter(
    (w) => w.length >= 3 && !STOP_WORDS.has(w) && !/^\d+$/.test(w)
  );
}

function tokenSetMatches(stepTokens, word) {
  const has = (w) => (stepTokens instanceof Set ? stepTokens.has(w) : stepTokens.includes(w));
  if (has(word)) return true;
  if (has(word + "s") || has(word + "es") || has(word + "d") || has(word + "ed")) return true;
  if (word.endsWith("s")) {
    const base = word.slice(0, -1);
    if (has(base) || has(base + "d")) return true;
  }
  if (word.endsWith("es")) {
    const base = word.slice(0, -2);
    if (has(base) || has(base + "d")) return true;
  }
  if (word.endsWith("d") && word.length >= 5) {
    const base = word.slice(0, -1);
    if (has(base) || has(base + "s")) return true;
  }
  if (word.endsWith("ed") && word.length >= 6) {
    const base = word.slice(0, -2);
    if (has(base) || has(base + "s")) return true;
  }
  if (word.endsWith("ies") && has(word.slice(0, -3) + "y")) return true;
  if (word.endsWith("y") && has(word.slice(0, -1) + "ies")) return true;

  const singularStem = (w) => {
    if (w.endsWith("ies") && w.length > 4) return w.slice(0, -3) + "y";
    if (w.endsWith("s") && !w.endsWith("ss") && w.length > 4) return w.slice(0, -1);
    return w;
  };
  const isWithinOneEdit = (a, b) => {
    if (a === b) return true;
    const n = a.length;
    const m = b.length;
    if (Math.abs(n - m) > 1) return false;
    let i = 0, j = 0, edits = 0;
    while (i < n && j < m) {
      if (a[i] === b[j]) {
        i++; j++;
      } else {
        edits++;
        if (edits > 1) return false;
        if (n > m) i++;
        else if (m > n) j++;
        else { i++; j++; }
      }
    }
    if (i < n || j < m) edits++;
    return edits <= 1;
  };

  const wStem = singularStem(word);
  if (wStem.length >= 6) {
    const wPre = wStem.slice(0, 2);
    const wLast = wStem[wStem.length - 1];
    const iter = stepTokens instanceof Set ? stepTokens : stepTokens;
    for (const tok of iter) {
      const tStem = singularStem(tok);
      if (
        tStem.length >= 6 &&
        Math.abs(wStem.length - tStem.length) <= 1 &&
        tStem.slice(0, 2) === wPre &&
        tStem[tStem.length - 1] === wLast &&
        isWithinOneEdit(wStem, tStem)
      ) {
        return true;
      }
    }
  }
  return false;
}

function stepHasCompetingQualifier(stepWords, headNoun, allowedQualifiers, allQualifiers) {
  for (let idx = 1; idx < stepWords.length; idx++) {
    const w = stepWords[idx];
    if (
      w === headNoun ||
      w === headNoun + "s" ||
      (headNoun.endsWith("s") && w === headNoun.slice(0, -1))
    ) {
      const prev = stepWords[idx - 1];
      if (allQualifiers.has(prev) && !allowedQualifiers.has(prev)) {
        return true;
      }
    }
  }
  return false;
}

function stepContainsModifierBeforeHead(stepWords, modifier, heads) {
  for (let idx = 0; idx < stepWords.length; idx++) {
    if (tokenSetMatches(new Set([stepWords[idx]]), modifier)) {
      const maxLookahead = Math.min(stepWords.length - 1, idx + 3);
      for (let nextIdx = idx + 1; nextIdx <= maxLookahead; nextIdx++) {
        const nextWord = stepWords[nextIdx];
        for (const h of heads) {
          if (tokenSetMatches(new Set([nextWord]), h)) {
            return true;
          }
        }
      }
    }
  }
  return false;
}

function stepContainsUnboundMatch(stepWords, word, ingTokenSet, compoundHeads) {
  for (let idx = 0; idx < stepWords.length; idx++) {
    const stepWord = stepWords[idx];
    if (tokenSetMatches(new Set([stepWord]), word)) {
      if (idx + 1 < stepWords.length) {
        const nextWord = stepWords[idx + 1];
        if (compoundHeads.has(nextWord) && !tokenSetMatches(new Set([stepWord]), nextWord)) {
          let ingHasThatHead = false;
          for (const ingTok of ingTokenSet) {
            if (tokenSetMatches(new Set([nextWord]), ingTok)) {
              ingHasThatHead = true;
              break;
            }
          }
          if (!ingHasThatHead) {
            continue;
          }
        }
      }
      return true;
    }
  }
  return false;
}

function stepMentionsIngredient(stepText, ingredientLine, isFinalStep = false) {
  const normalizedStep = normalizeText(stepText);
  const rawNormalizedIng = normalizeText(ingredientLine);
  const normalizedIng = stripEditorialNotes(rawNormalizedIng);

  const stepWords = tokenizeAlphanumeric(normalizedStep);
  const stepTokens = new Set(stepWords);
  if (stepTokens.size === 0) return false;

  const ingWords = significantIngredientTokens(normalizedIng);
  const ingTokenSet = new Set(ingWords);
  if (ingWords.length === 0) return false;

  const isGarnishIngredient = hasGarnishOrServingRole(rawNormalizedIng);
  const garnishStepKeywords = new Set([
    "garnish", "garnishes", "serve", "serving", "top", "topping",
    "toppings", "sprinkle", "finish", "divide", "plate", "platter"
  ]);

  // 1. Transformative / derivative product head nouns:
  //    "Beef Broth", "Tomato Paste", "Garlic Powder", "Olive Oil", "Rice Vinegar", etc.
  const transformativeNouns = new Set([
    "powder", "paste", "extract", "essence",
    "broth", "stock", "bouillon",
    "starch", "flour", "meal",
    "vinegar", "oil", "juice", "zest"
  ]);
  const brothSynonyms = ["broth", "stock", "bouillon"];
  const activeTransformativeHeads = new Set(
    ingWords.filter((w) => transformativeNouns.has(w))
  );

  for (const trans of activeTransformativeHeads) {
    if (brothSynonyms.includes(trans)) {
      if (!brothSynonyms.some((b) => tokenSetMatches(stepTokens, b))) {
        return false;
      }
    } else if (trans === "powder") {
      if (
        !tokenSetMatches(stepTokens, trans) &&
        !stepTokens.has("spice") &&
        !stepTokens.has("spices") &&
        !stepTokens.has("seasoning") &&
        !stepTokens.has("seasonings")
      ) {
        return false;
      }
    } else {
      if (!tokenSetMatches(stepTokens, trans)) {
        return false;
      }
    }
  }

  // 2. Produce/chili peppers vs. seasoning pepper
  const chiliOrProducePepperSpecifiers = new Set([
    "jalapeno", "jalapenos", "bell", "serrano", "poblano", "habanero", "anaheim",
    "cayenne", "chili", "chile", "chipotle", "banana", "cubanelle", "padron",
    "shishito", "sweet", "green", "red", "yellow", "orange", "mini", "roasted"
  ]);
  const hasPepperWord = ingTokenSet.has("pepper") || ingTokenSet.has("peppers");
  const hasPepperSpecifier = ingWords.some((w) => chiliOrProducePepperSpecifiers.has(w));

  // 3. Shared generic nouns & qualifiers
  const genericHeadNouns = [
    "pepper", "peppers", "oil", "vinegar", "onion", "onions", "sugar",
    "wine", "sauce", "milk", "cream", "butter", "salt", "broth", "stock", "paste", "juice", "zest", "flour", "starch"
  ];
  const qualifiers = new Set([
    "olive", "sesame", "vegetable", "canola", "coconut", "peanut", "avocado", "sunflower",
    "white", "red", "balsamic", "apple", "cider", "rice", "distilled", "malt", "sherry",
    "yellow", "green", "sweet", "spring", "brown", "powdered", "confectioners", "granulated", "caster",
    "soy", "fish", "worcestershire", "hot", "bbq", "barbecue", "tomato", "marinara", "oyster", "hoisin",
    "almond", "oat", "evaporated", "condensed", "heavy", "sour", "kosher", "sea", "celery", "garlic",
    "beef", "chicken", "pork", "turkey", "mushroom", "bone", "curry", "chili", "chile",
    "lemon", "lime", "orange", "corn", "potato", "tapioca", "wheat"
  ]);

  let candidateWords = [...ingWords];

  if (activeTransformativeHeads.size > 0) {
    const allowedHeadMatches = new Set(activeTransformativeHeads);
    if (brothSynonyms.some((b) => activeTransformativeHeads.has(b))) {
      for (const b of brothSynonyms) allowedHeadMatches.add(b);
    }
    candidateWords = candidateWords.filter((word) => {
      if (activeTransformativeHeads.has(word)) return true;
      return stepContainsModifierBeforeHead(stepWords, word, allowedHeadMatches);
    });
  }

  if (hasPepperWord && hasPepperSpecifier) {
    const stepIsSeasoningPepper =
      normalizedStep.includes("salt and pepper") ||
      normalizedStep.includes("salt & pepper") ||
      normalizedStep.includes("black pepper") ||
      normalizedStep.includes("white pepper") ||
      normalizedStep.includes("ground pepper") ||
      normalizedStep.includes("cracked pepper") ||
      normalizedStep.includes("pepper to taste");

    if (stepIsSeasoningPepper || !stepTokens.has("peppers")) {
      candidateWords = candidateWords.filter((w) => w !== "pepper" && w !== "peppers");
    }
  }

  const ingQualifiers = new Set(ingWords.filter((w) => qualifiers.has(w)));
  if (ingQualifiers.size > 0) {
    const hasGarnishWordInStep = Array.from(garnishStepKeywords).some((k) => stepTokens.has(k));
    for (const head of genericHeadNouns) {
      if (!ingTokenSet.has(head)) continue;
      let stepHasIngQualifier = false;
      for (const q of ingQualifiers) {
        if (tokenSetMatches(stepTokens, q)) {
          stepHasIngQualifier = true;
          break;
        }
      }
      if (!stepHasIngQualifier) {
        if (stepHasCompetingQualifier(stepWords, head, ingQualifiers, qualifiers)) {
          candidateWords = candidateWords.filter(
            (w) => w !== head && w !== head + "s" && w.slice(0, -1) !== head
          );
        }
        if (["sauce", "milk", "paste"].includes(head)) {
          candidateWords = candidateWords.filter((w) => w !== head);
        }
        if (isGarnishIngredient && !isFinalStep && !hasGarnishWordInStep) {
          candidateWords = candidateWords.filter(
            (w) => w !== head && w !== head + "s" && w.slice(0, -1) !== head
          );
        }
      }
    }
  }

  // 4. Bound Compound Modifier Suppression
  const compoundHeads = new Set([
    "sauce", "sauces", "butter", "oil", "oils", "vinegar", "milk", "cream", "paste",
    "powder", "flour", "broth", "stock", "extract", "dressing", "syrup", "starch"
  ]);

  for (const word of candidateWords) {
    if (stepContainsUnboundMatch(stepWords, word, ingTokenSet, compoundHeads)) {
      return true;
    }
  }
  return false;
}

function matchedIngredientIndices(stepIndex, steps, ingredients) {
  if (!Array.isArray(steps) || !Array.isArray(ingredients)) return new Set();
  if (stepIndex < 0 || stepIndex >= steps.length || ingredients.length === 0) return new Set();

  const getStepStr = (s) => (typeof s === "string" ? s : s.text || "");
  const getIngStr = (i) => (typeof i === "string" ? i : i.text || "");

  const garnishStepKeywords = new Set([
    "garnish", "garnishes", "serve", "serving", "top", "topping",
    "toppings", "sprinkle", "finish", "divide", "plate", "platter"
  ]);
  const sharedHeads = [
    "oil", "onion", "onions", "vinegar", "sugar", "flour", "garlic",
    "butter", "pepper", "peppers", "salt", "broth", "stock", "sauce", "milk", "cream", "cheese"
  ];
  const collectiveSpiceTriggers = ["spice", "spices", "seasoning", "seasonings", "herb", "herbs"];
  const spiceAndHerbLexicon = new Set([
    "cumin", "paprika", "cinnamon", "coriander", "turmeric", "cayenne", "oregano", "thyme",
    "rosemary", "basil", "nutmeg", "clove", "cloves", "allspice", "cardamom", "ginger",
    "curry", "masala", "garam", "fennel", "dill", "bay", "parsley", "cilantro", "sage",
    "marjoram", "tarragon", "zaatar", "sumac", "saffron", "fenugreek", "caraway", "anise",
    "mustard", "cajun", "creole", "tajin", "chili", "chile", "powder", "flakes",
    "peppercorn", "peppercorns", "seasoning", "spice", "spices", "herb", "herbs"
  ]);

  const isGarnishIng = ingredients.map((i) => hasGarnishOrServingRole(normalizeText(getIngStr(i))));
  const isDividedIng = ingredients.map((i) => isDividedIngredientLine(normalizeText(getIngStr(i))));

  const matchedInGarnishStep = new Set();
  const everExplicitlyMatched = new Set();

  for (let sIdx = 0; sIdx < steps.length; sIdx++) {
    const finalFlag = sIdx === steps.length - 1;
    const sStr = getStepStr(steps[sIdx]);
    const sTokens = new Set(tokenizeAlphanumeric(normalizeText(sStr)));
    const isGarnishStep =
      finalFlag || Array.from(garnishStepKeywords).some((k) => sTokens.has(k));

    for (let iIdx = 0; iIdx < ingredients.length; iIdx++) {
      if (stepMentionsIngredient(sStr, getIngStr(ingredients[iIdx]), finalFlag)) {
        everExplicitlyMatched.add(iIdx);
        if (isGarnishIng[iIdx] && isGarnishStep) {
          matchedInGarnishStep.add(iIdx);
        }
      }
    }
  }

  const consumedByEarlierSteps = new Set();

  for (let sIdx = 0; sIdx <= stepIndex; sIdx++) {
    const stepText = getStepStr(steps[sIdx]);
    const isFinalStep = sIdx === steps.length - 1;
    const normalizedStep = normalizeText(stepText);
    const stepWords = tokenizeAlphanumeric(normalizedStep);
    const stepTokens = new Set(stepWords);
    const isGarnishStep =
      isFinalStep || Array.from(garnishStepKeywords).some((k) => stepTokens.has(k));
    const stepAllowsReuse = stepHasSplitOrRemainderPhrase(normalizedStep);

    // 1. Per-ingredient lexical match for step `sIdx`
    const matched = new Set();
    for (let idx = 0; idx < ingredients.length; idx++) {
      if (isGarnishIng[idx] && !isGarnishStep && matchedInGarnishStep.has(idx)) {
        continue;
      }
      if (stepMentionsIngredient(stepText, getIngStr(ingredients[idx]), isFinalStep)) {
        matched.add(idx);
      }
    }

    // 2. Prior-step consumption filter
    for (const idx of Array.from(matched)) {
      if (consumedByEarlierSteps.has(idx) && !isDividedIng[idx] && !stepAllowsReuse) {
        matched.delete(idx);
      }
    }

    if (matched.size > 1) {
      // 3. Shared generic head noun disambiguation
      for (const head of sharedHeads) {
        if (!tokenSetMatches(stepTokens, head)) continue;

        const matchingThisHead = Array.from(matched).filter((idx) => {
          const tokens = significantIngredientTokens(getIngStr(ingredients[idx]));
          return tokens.some((t) => tokenSetMatches(new Set([head]), t));
        });
        if (matchingThisHead.length <= 1) continue;

        const explicitlyQualified = matchingThisHead.filter((idx) => {
          const otherTokens = significantIngredientTokens(getIngStr(ingredients[idx])).filter(
            (t) => !tokenSetMatches(new Set([head]), t)
          );
          return otherTokens.length > 0 && otherTokens.some((t) => tokenSetMatches(stepTokens, t));
        });
        if (explicitlyQualified.length > 0) {
          const keep = new Set(explicitlyQualified);
          for (const idx of matchingThisHead) {
            if (!keep.has(idx)) matched.delete(idx);
          }
          continue;
        }

        const unqualified = matchingThisHead.filter((idx) => {
          const otherTokens = significantIngredientTokens(getIngStr(ingredients[idx])).filter(
            (t) => !tokenSetMatches(new Set([head]), t)
          );
          return otherTokens.length === 0;
        });
        if (unqualified.length > 0) {
          const keep = new Set(unqualified);
          for (const idx of matchingThisHead) {
            if (!keep.has(idx)) matched.delete(idx);
          }
          continue;
        }

        const unusedInEarlierSteps = matchingThisHead.filter(
          (idx) => !consumedByEarlierSteps.has(idx)
        );
        if (unusedInEarlierSteps.length > 0 && unusedInEarlierSteps.length < matchingThisHead.length) {
          const keep = new Set(unusedInEarlierSteps);
          for (const idx of matchingThisHead) {
            if (!keep.has(idx)) matched.delete(idx);
          }
        }
      }

      // 4. Contiguous-Cluster Gap Outlier Pruning
      const sorted = Array.from(matched).sort((a, b) => a - b);
      if (sorted.length >= 3) {
        const clusters = [];
        for (const idx of sorted) {
          if (clusters.length > 0) {
            const lastCluster = clusters[clusters.length - 1];
            const prev = lastCluster[lastCluster.length - 1];
            if (idx - prev <= 2) {
              lastCluster.push(idx);
              continue;
            }
          }
          clusters.push([idx]);
        }

        let primaryCluster = null;
        for (const c of clusters) {
          if (!primaryCluster || c.length > primaryCluster.length) {
            primaryCluster = c;
          }
        }

        if (primaryCluster && primaryCluster.length >= 2) {
          const primaryMin = primaryCluster[0];
          const primaryMax = primaryCluster[primaryCluster.length - 1];
          const primaryTokens = new Set();
          for (const pIdx of primaryCluster) {
            for (const t of significantIngredientTokens(getIngStr(ingredients[pIdx]))) {
              primaryTokens.add(t);
            }
          }

          for (const cluster of clusters) {
            if (cluster.length !== 1) continue;
            const outlierIdx = cluster[0];
            const gap =
              outlierIdx < primaryMin ? primaryMin - outlierIdx - 1 : outlierIdx - primaryMax - 1;
            if (gap < 3) continue;

            const outlierTokens = new Set(
              significantIngredientTokens(getIngStr(ingredients[outlierIdx]))
            );
            let sharesWordWithPrimary = false;
            for (const t of outlierTokens) {
              if (primaryTokens.has(t)) {
                sharesWordWithPrimary = true;
                break;
              }
            }

            const usedEarlier = consumedByEarlierSteps.has(outlierIdx);
            let usedLater = false;
            if (sIdx + 1 < steps.length) {
              for (let nextIdx = sIdx + 1; nextIdx < steps.length; nextIdx++) {
                if (
                  stepMentionsIngredient(
                    getStepStr(steps[nextIdx]),
                    getIngStr(ingredients[outlierIdx]),
                    nextIdx === steps.length - 1
                  )
                ) {
                  usedLater = true;
                  break;
                }
              }
            }

            if (sharesWordWithPrimary || usedEarlier || usedLater) {
              matched.delete(outlierIdx);
            }
          }
        }
      }
    }

    // 5. Unclaimed Interior Gap & Collective Spice/Seasoning Bridging
    const postPruneSorted = Array.from(matched).sort((a, b) => a - b);
    if (postPruneSorted.length >= 2) {
      for (let pairIdx = 0; pairIdx < postPruneSorted.length - 1; pairIdx++) {
        const low = postPruneSorted[pairIdx];
        const high = postPruneSorted[pairIdx + 1];
        const gapCount = high - low - 1;
        if (gapCount >= 1 && gapCount <= 6) {
          let allUnclaimed = true;
          for (let k = low + 1; k < high; k++) {
            if (everExplicitlyMatched.has(k) || consumedByEarlierSteps.has(k)) {
              allUnclaimed = false;
              break;
            }
          }
          if (allUnclaimed) {
            for (let k = low + 1; k < high; k++) {
              matched.add(k);
            }
          }
        }
      }
    }

    if (collectiveSpiceTriggers.some((w) => stepTokens.has(w))) {
      for (let iIdx = 0; iIdx < ingredients.length; iIdx++) {
        if (everExplicitlyMatched.has(iIdx) || consumedByEarlierSteps.has(iIdx)) continue;
        const ingTokens = significantIngredientTokens(getIngStr(ingredients[iIdx]));
        if (ingTokens.some((t) => spiceAndHerbLexicon.has(t))) {
          matched.add(iIdx);
        }
      }
    }

    if (sIdx === stepIndex) {
      return matched;
    }
    for (const m of matched) {
      consumedByEarlierSteps.add(m);
    }
  }

  return new Set();
}

// --- Plaintext & Markdown Formatting ---

function normalizeRecipe(r) {
  if (!r || typeof r !== "object") return null;
  return {
    ...r,
    imageUrl: r.imageUrl || r.image_url || null,
    sourceUrl: r.sourceUrl || r.source_url || null,
    prepTime: r.prepTime || r.prep_time || null,
    cookTime: r.cookTime || r.cook_time || null,
    totalTime: r.totalTime || r.total_time || null,
    ingredients: Array.isArray(r.ingredients)
      ? r.ingredients.map((i) =>
          typeof i === "string"
            ? { text: i, section: null }
            : { text: i.text || "", section: i.section || null }
        )
      : [],
    instructions: Array.isArray(r.instructions)
      ? r.instructions.map((s, idx) => {
          if (typeof s === "string") {
            return { stepNumber: idx + 1, title: null, text: s, section: null };
          }
          const rawTitle = s.title ? String(s.title).trim() : "";
          const stepText = s.text || "";
          const isRedundantTitle =
            !rawTitle ||
            /^(?:step\s*#?\s*\d+|\d+)[\s:.\-)*]*$/i.test(rawTitle) ||
            stepText.trim().toLowerCase().startsWith(rawTitle.toLowerCase());
          return {
            stepNumber: s.stepNumber || s.step_number || idx + 1,
            title: isRedundantTitle ? null : rawTitle,
            text: stepText,
            section: s.section || null,
          };
        })
      : [],
    cookHistory: Array.isArray(r.cookHistory || r.cook_history)
      ? (r.cookHistory || r.cook_history)
          .filter((e) => e && typeof e === "object" && (e.cookedAt || e.cooked_at))
          .map((e) => ({
            cookedAt: String(e.cookedAt || e.cooked_at),
            rating:
              typeof e.rating === "number" && e.rating >= 1 && e.rating <= 5
                ? Math.round(e.rating)
                : undefined,
            note: e.note ? String(e.note).trim() : undefined,
          }))
      : [],
  };
}

function formatCookDateShort(isoStr) {
  if (!isoStr) return "";
  const d = new Date(isoStr);
  if (Number.isNaN(d.getTime())) return String(isoStr);
  return d.toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  });
}

function formatCookStarsText(rating) {
  if (!rating || rating < 1) return "";
  const r = Math.min(5, Math.max(1, Math.round(rating)));
  return "★".repeat(r) + "☆".repeat(5 - r);
}

function formatIngredientsPlaintext(recipe) {
  if (!recipe || !Array.isArray(recipe.ingredients)) return "";
  const lines = [];
  let currentSection = null;
  for (const ing of recipe.ingredients) {
    if (ing.section && ing.section !== currentSection) {
      currentSection = ing.section;
      if (lines.length > 0) lines.push("");
      lines.push(`[${currentSection}]`);
    }
    lines.push(`• ${ing.text}`);
  }
  return lines.join("\n");
}

function formatRecipeMarkdown(recipe) {
  if (!recipe) return "";
  recipe = normalizeRecipe(recipe);
  const lines = [`# ${recipe.title || "Recipe"}`];
  if (recipe.description) {
    lines.push("", recipe.description);
  }
  const meta = [];
  if (recipe.prepTime) meta.push(`**Prep:** ${recipe.prepTime}`);
  if (recipe.cookTime) meta.push(`**Cook:** ${recipe.cookTime}`);
  if (recipe.totalTime) meta.push(`**Total:** ${recipe.totalTime}`);
  if (recipe.yield) meta.push(`**Yield:** ${recipe.yield}`);
  if (recipe.cuisine) meta.push(`**Cuisine:** ${recipe.cuisine}`);
  if (recipe.category) meta.push(`**Category:** ${recipe.category}`);
  if (meta.length > 0) {
    lines.push("", meta.join(" | "));
  }
  if (Array.isArray(recipe.ingredients) && recipe.ingredients.length > 0) {
    lines.push("", "## Ingredients");
    let currentSection = null;
    for (const ing of recipe.ingredients) {
      if (ing.section && ing.section !== currentSection) {
        currentSection = ing.section;
        lines.push("", `### ${currentSection}`);
      }
      lines.push(`- ${ing.text}`);
    }
  }
  if (Array.isArray(recipe.instructions) && recipe.instructions.length > 0) {
    lines.push("", "## Instructions");
    let currentSection = null;
    recipe.instructions.forEach((step, idx) => {
      if (step.section && step.section !== currentSection) {
        currentSection = step.section;
        lines.push("", `### ${currentSection}`);
      }
      const num = step.stepNumber || idx + 1;
      if (step.title) {
        lines.push(`${num}. **${step.title}**: ${step.text}`);
      } else {
        lines.push(`${num}. ${step.text}`);
      }
    });
  }
  if (recipe.nutrition && typeof recipe.nutrition === "object" && Object.keys(recipe.nutrition).length > 0) {
    lines.push("", "## Nutrition");
    for (const k of Object.keys(recipe.nutrition).sort()) {
      lines.push(`- **${k}:** ${recipe.nutrition[k]}`);
    }
  }
  if (Array.isArray(recipe.cookHistory) && recipe.cookHistory.length > 0) {
    lines.push("", `## Cook Log (${recipe.cookHistory.length})`);
    for (const entry of recipe.cookHistory) {
      let line = `- **${formatCookDateShort(entry.cookedAt)}**`;
      if (entry.rating) {
        line += ` ${formatCookStarsText(entry.rating)}`;
      }
      if (entry.note) {
        line += ` — ${entry.note}`;
      }
      lines.push(line);
    }
  }
  return lines.join("\n");
}

function escapeHtml(str) {
  if (!str) return "";
  return String(str)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;");
}

function showToast(msg) {
  const toast = document.getElementById("toast");
  if (!toast) return;
  toast.textContent = msg;
  toast.classList.remove("hidden");
  clearTimeout(showToast._timer);
  showToast._timer = setTimeout(() => toast.classList.add("hidden"), 2000);
}

// --- UI Rendering (Browser Context) ---

function toggleIngredient(idx) {
  if (checkedIngredients.has(idx)) {
    checkedIngredients.delete(idx);
  } else {
    checkedIngredients.add(idx);
  }
  renderCardIngredients();
  renderWizardStep();
}

function renderCardIngredients() {
  const listEl = document.getElementById("ingredients-list");
  const countEl = document.getElementById("ingredients-count");
  const resetBtn = document.getElementById("reset-checks-btn");
  if (!listEl || !currentRecipe) return;

  const ingredients = currentRecipe.ingredients || [];
  if (countEl) countEl.textContent = String(ingredients.length);
  if (resetBtn) {
    resetBtn.classList.toggle("hidden", checkedIngredients.size === 0);
  }

  listEl.innerHTML = "";
  let currentSection = null;
  ingredients.forEach((ing, idx) => {
    if (ing.section && ing.section !== currentSection) {
      currentSection = ing.section;
      const sec = document.createElement("div");
      sec.className = "sub-section-header";
      sec.textContent = currentSection;
      listEl.appendChild(sec);
    }

    const row = document.createElement("label");
    const isChecked = checkedIngredients.has(idx);
    row.className = "ingredient-row" + (isChecked ? " checked" : "");
    const cb = document.createElement("input");
    cb.type = "checkbox";
    cb.checked = isChecked;
    cb.addEventListener("change", () => toggleIngredient(idx));

    const span = document.createElement("span");
    span.textContent = ing.text;

    row.appendChild(cb);
    row.appendChild(span);
    listEl.appendChild(row);
  });
}

function renderRecipeCard() {
  if (!currentRecipe) return;
  document.title = `${currentRecipe.title || "Recipe"} — Stash Recipe Card`;

  const titleEl = document.getElementById("recipe-title");
  if (titleEl) titleEl.textContent = currentRecipe.title || "Untitled Recipe";

  const sourceLink = document.getElementById("source-link");
  if (sourceLink && currentRecipe.sourceUrl) {
    sourceLink.href = currentRecipe.sourceUrl;
    sourceLink.classList.remove("hidden");
  }

  const badgesEl = document.getElementById("recipe-badges");
  if (badgesEl) {
    badgesEl.innerHTML = "";
    [currentRecipe.category, currentRecipe.cuisine].filter(Boolean).forEach((b) => {
      const span = document.createElement("span");
      span.className = "recipe-badge";
      span.textContent = b;
      badgesEl.appendChild(span);
    });
  }

  const bylineEl = document.getElementById("recipe-byline");
  if (bylineEl) {
    const parts = [];
    if (currentRecipe.author) parts.push(`By ${currentRecipe.author}`);
    if (currentRecipe.sourceUrl) {
      try {
        parts.push(new URL(currentRecipe.sourceUrl).hostname.replace(/^www\./, ""));
      } catch {}
    }
    bylineEl.textContent = parts.join(" • ");
  }

  const descEl = document.getElementById("recipe-description");
  if (descEl) {
    if (currentRecipe.description) {
      descEl.textContent = currentRecipe.description;
      descEl.classList.remove("hidden");
    } else {
      descEl.classList.add("hidden");
    }
  }

  const imgEl = document.getElementById("recipe-image");
  if (imgEl) {
    if (currentRecipe.imageUrl) {
      imgEl.src = currentRecipe.imageUrl;
      imgEl.classList.remove("hidden");
      imgEl.onerror = () => imgEl.classList.add("hidden");
    } else {
      imgEl.classList.add("hidden");
    }
  }

  const metaBar = document.getElementById("recipe-meta-bar");
  const cookHistory = Array.isArray(currentRecipe.cookHistory) ? currentRecipe.cookHistory : [];
  if (metaBar) {
    let cookedSummary = null;
    if (cookHistory.length > 0) {
      const lastEntry = cookHistory[cookHistory.length - 1];
      const lastDate = formatCookDateShort(lastEntry.cookedAt);
      cookedSummary =
        cookHistory.length === 1
          ? `1× (${lastDate})`
          : `${cookHistory.length}× (last ${lastDate})`;
    }
    const items = [
      ["Prep Time", currentRecipe.prepTime],
      ["Cook Time", currentRecipe.cookTime],
      ["Total Time", currentRecipe.totalTime],
      ["Yield", currentRecipe.yield],
      ["Cooked", cookedSummary],
    ].filter(([, val]) => Boolean(val));

    if (items.length > 0) {
      metaBar.innerHTML = items
        .map(
          ([label, val]) =>
            `<div class="meta-item"><span class="meta-label">${escapeHtml(label)}</span><span class="meta-value">${escapeHtml(val)}</span></div>`
        )
        .join("");
      metaBar.classList.remove("hidden");
    } else {
      metaBar.classList.add("hidden");
    }
  }

  renderCardIngredients();

  // Cook Log
  const cookLogSec = document.getElementById("cook-log-section");
  const cookLogCount = document.getElementById("cook-log-count");
  const cookLogList = document.getElementById("cook-log-list");
  if (cookLogSec && cookLogList) {
    if (cookLogCount) cookLogCount.textContent = String(cookHistory.length);
    if (cookHistory.length > 0) {
      cookLogList.innerHTML = cookHistory
        .slice()
        .reverse()
        .map((entry) => {
          const dateLabel = escapeHtml(formatCookDateShort(entry.cookedAt));
          const stars = entry.rating
            ? `<span class="cook-log-stars">${escapeHtml(formatCookStarsText(entry.rating))}</span>`
            : "";
          const noteHtml = entry.note
            ? `<div class="cook-log-note">${escapeHtml(entry.note)}</div>`
            : "";
          return `<div class="cook-log-item"><div class="cook-log-top"><span class="cook-log-date">🍳 ${dateLabel}</span>${stars}</div>${noteHtml}</div>`;
        })
        .join("");
      cookLogSec.classList.remove("hidden");
    } else {
      cookLogSec.classList.add("hidden");
    }
  }

  // Nutrition
  const nutSec = document.getElementById("nutrition-section");
  const nutGrid = document.getElementById("nutrition-grid");
  if (nutSec && nutGrid) {
    const nut = currentRecipe.nutrition;
    if (nut && typeof nut === "object" && Object.keys(nut).length > 0) {
      nutGrid.innerHTML = Object.entries(nut)
        .map(
          ([k, v]) =>
            `<div class="nutrition-pill"><strong>${escapeHtml(k)}:</strong> ${escapeHtml(v)}</div>`
        )
        .join("");
      nutSec.classList.remove("hidden");
    } else {
      nutSec.classList.add("hidden");
    }
  }

  // Instructions
  const instList = document.getElementById("instructions-list");
  const instCount = document.getElementById("instructions-count");
  const instructions = currentRecipe.instructions || [];
  if (instCount) instCount.textContent = String(instructions.length);
  if (instList) {
    instList.innerHTML = "";
    let currentSection = null;
    instructions.forEach((step, idx) => {
      if (step.section && step.section !== currentSection) {
        currentSection = step.section;
        const sec = document.createElement("div");
        sec.className = "sub-section-header";
        sec.textContent = currentSection;
        instList.appendChild(sec);
      }

      const card = document.createElement("div");
      card.className = "step-card";
      const num = step.stepNumber || idx + 1;
      card.innerHTML = `
        <div class="step-badge">${num}</div>
        <div class="step-content">
          ${step.title ? `<div class="step-title">${escapeHtml(step.title)}</div>` : ""}
          <div class="step-text">${escapeHtml(step.text)}</div>
        </div>
      `;
      instList.appendChild(card);
    });
  }
}

function renderWizardStep() {
  if (!currentRecipe) return;
  const steps = currentRecipe.instructions || [];
  const ingredients = currentRecipe.ingredients || [];
  if (steps.length === 0) return;

  currentStepIndex = Math.max(0, Math.min(currentStepIndex, steps.length - 1));
  const step = steps[currentStepIndex];
  const stepNum = currentStepIndex + 1;
  const pct = Math.round((stepNum / steps.length) * 100);

  const counterEl = document.getElementById("wizard-step-counter");
  const pctEl = document.getElementById("wizard-progress-pct");
  const fillEl = document.getElementById("wizard-progress-fill");
  if (counterEl) counterEl.textContent = `Step ${stepNum} of ${steps.length}`;
  if (pctEl) pctEl.textContent = `${pct}%`;
  if (fillEl) fillEl.style.width = `${pct}%`;

  const stepPill = document.getElementById("wizard-step-pill");
  if (stepPill) stepPill.textContent = `STEP ${stepNum}`;

  const secPill = document.getElementById("wizard-section-pill");
  if (secPill) {
    if (step.section) {
      secPill.textContent = step.section;
      secPill.classList.remove("hidden");
    } else {
      secPill.classList.add("hidden");
    }
  }

  const stepTitle = document.getElementById("wizard-step-title");
  if (stepTitle) {
    if (step.title) {
      stepTitle.textContent = step.title;
      stepTitle.classList.remove("hidden");
    } else {
      stepTitle.classList.add("hidden");
    }
  }

  const stepText = document.getElementById("wizard-step-text");
  if (stepText) stepText.textContent = step.text;

  // Smart culinary ingredient matching for this step
  const matchedSet = matchedIngredientIndices(currentStepIndex, steps, ingredients);

  const needBadge = document.getElementById("wizard-need-now-badge");
  if (needBadge) {
    if (matchedSet.size > 0) {
      needBadge.textContent = `Need Now: ${matchedSet.size}`;
      needBadge.classList.remove("hidden");
    } else {
      needBadge.classList.add("hidden");
    }
  }

  // Sidebar ingredients: keep canonical recipe order with section headers and highlight active-step ingredients in place
  const sidebarList = document.getElementById("wizard-ingredients-list");
  if (sidebarList) {
    sidebarList.innerHTML = "";
    let currentSection = null;
    let firstNeededRow = null;

    ingredients.forEach((ing, idx) => {
      if (ing.section && ing.section !== currentSection) {
        currentSection = ing.section;
        const sec = document.createElement("div");
        sec.className = "sub-section-header";
        sec.textContent = currentSection;
        sidebarList.appendChild(sec);
      }

      const isNeeded = matchedSet.has(idx);
      const isChecked = checkedIngredients.has(idx);

      const row = document.createElement("label");
      row.className =
        "wizard-ing-item" +
        (isNeeded ? " needed-now" : "") +
        (isChecked ? " checked" : "");

      const cb = document.createElement("input");
      cb.type = "checkbox";
      cb.checked = isChecked;
      cb.addEventListener("change", () => toggleIngredient(idx));

      const span = document.createElement("span");
      span.className = "ing-text";
      span.textContent = ing.text;

      row.appendChild(cb);
      row.appendChild(span);

      if (isNeeded) {
        const pill = document.createElement("span");
        pill.className = "step-match-pill";
        pill.textContent = `Step ${stepNum}`;
        row.appendChild(pill);
        if (!firstNeededRow) firstNeededRow = row;
      }

      sidebarList.appendChild(row);
    });

    if (firstNeededRow && typeof firstNeededRow.scrollIntoView === "function") {
      firstNeededRow.scrollIntoView({ block: "nearest", behavior: "smooth" });
    }
  }

  // Callout chips inside active step card
  const calloutBox = document.getElementById("wizard-step-ingredients-callout");
  const calloutList = document.getElementById("wizard-step-callout-list");
  if (calloutBox && calloutList) {
    if (matchedSet.size > 0) {
      calloutList.innerHTML = "";
      Array.from(matchedSet)
        .sort((a, b) => a - b)
        .forEach((idx) => {
          const ing = ingredients[idx];
          const isChecked = checkedIngredients.has(idx);
          const chip = document.createElement("button");
          chip.type = "button";
          chip.className = "callout-chip" + (isChecked ? " checked" : "");
          chip.textContent = `${isChecked ? "✓ " : "○ "}${ing.text}`;
          chip.addEventListener("click", () => toggleIngredient(idx));
          calloutList.appendChild(chip);
        });
      calloutBox.classList.remove("hidden");
    } else {
      calloutBox.classList.add("hidden");
    }
  }

  // Mini steps overview
  const miniSteps = document.getElementById("wizard-mini-steps");
  if (miniSteps) {
    miniSteps.innerHTML = "";
    let activeMiniRow = null;
    steps.forEach((s, idx) => {
      const row = document.createElement("div");
      const isActive = idx === currentStepIndex;
      row.className =
        "mini-step-row" +
        (isActive ? " active" : idx < currentStepIndex ? " completed" : "");
      const preview = s.text.length > 90 ? s.text.slice(0, 90) + "…" : s.text;
      row.textContent = `${idx + 1}. ${preview}`;
      row.addEventListener("click", () => {
        currentStepIndex = idx;
        renderWizardStep();
      });
      if (isActive) activeMiniRow = row;
      miniSteps.appendChild(row);
    });
    if (activeMiniRow && typeof activeMiniRow.scrollIntoView === "function") {
      activeMiniRow.scrollIntoView({ block: "nearest", behavior: "smooth" });
    }
  }

  const prevBtn = document.getElementById("wizard-prev-btn");
  const nextBtn = document.getElementById("wizard-next-btn");
  const isFinalStep = currentStepIndex === steps.length - 1;
  if (prevBtn) prevBtn.disabled = currentStepIndex === 0;
  if (nextBtn) {
    nextBtn.textContent = isFinalStep ? "✓ Finish Cooking" : "Next Step →";
  }

  const finishLogBox = document.getElementById("wizard-finish-log-box");
  if (finishLogBox) {
    if (isFinalStep) {
      finishLogBox.classList.remove("hidden");
      const logCb = document.getElementById("wizard-log-cooked-cb");
      if (logCb) logCb.checked = logCookedEnabled;
      const detailsEl = document.getElementById("wizard-finish-log-details");
      if (detailsEl) detailsEl.classList.toggle("hidden", !logCookedEnabled);
      const noteInput = document.getElementById("wizard-cook-note");
      if (noteInput && noteInput.value !== pendingCookNote) {
        noteInput.value = pendingCookNote;
      }
      renderWizardRatingStars();
    } else {
      finishLogBox.classList.add("hidden");
    }
  }

  updateWizardSpeechButtons();
  if (currentMode === "cook" && cookingAutoSpeak) {
    speakCurrentWizardStep();
  } else {
    stopSpeakingStep();
  }
}

function renderWizardRatingStars() {
  const container = document.getElementById("wizard-rating-stars");
  if (!container) return;
  const buttons = container.querySelectorAll(".star-btn");
  buttons.forEach((btn) => {
    const val = Number(btn.getAttribute("data-rating") || 0);
    const active = pendingCookRating > 0 && val <= pendingCookRating;
    btn.textContent = active ? "★" : "☆";
    btn.classList.toggle("active", active);
  });
}

async function finishCookingSession() {
  if (!currentRecipe) {
    setMode("card");
    return;
  }

  if (logCookedEnabled) {
    const entry = {
      cookedAt: new Date().toISOString(),
    };
    if (pendingCookRating >= 1 && pendingCookRating <= 5) {
      entry.rating = pendingCookRating;
    }
    const trimmedNote = (pendingCookNote || "").trim();
    if (trimmedNote) {
      entry.note = trimmedNote;
    }

    if (!Array.isArray(currentRecipe.cookHistory)) {
      currentRecipe.cookHistory = [];
    }
    currentRecipe.cookHistory.push(entry);

    try {
      if (typeof chrome !== "undefined" && chrome.storage && chrome.storage.local) {
        await chrome.storage.local.set({ stashActiveRecipe: currentRecipe });
      }
    } catch {}

    // Persist to native Stash host if stashed or stash now with ["recipe", "cooked"]
    try {
      if (currentRecipeItemId && currentRecipeItemId !== "stashed") {
        await sendNativeMessageFromPage({
          action: "save_recipe",
          item_id: currentRecipeItemId,
          recipe: currentRecipe,
          tags: ["recipe", "cooked"],
        });
      } else if (currentRecipe.sourceUrl) {
        const checkResp = await sendNativeMessageFromPage({
          action: "check_url",
          url: currentRecipe.sourceUrl,
        });
        if (checkResp && checkResp.ok && checkResp.exists && checkResp.item && checkResp.item.id) {
          currentRecipeItemId = checkResp.item.id;
          await sendNativeMessageFromPage({
            action: "save_recipe",
            item_id: currentRecipeItemId,
            recipe: currentRecipe,
            tags: ["recipe", "cooked"],
          });
        } else {
          const stashResp = await sendNativeMessageFromPage({
            action: "stash_url",
            url: currentRecipe.sourceUrl,
            title: currentRecipe.title || "Recipe",
            tags: ["recipe", "cooked"],
            recipe: currentRecipe,
          });
          if (stashResp && stashResp.ok && stashResp.item && stashResp.item.id) {
            currentRecipeItemId = stashResp.item.id;
            const stashBtn = document.getElementById("stash-recipe-btn");
            if (stashBtn) stashBtn.classList.add("hidden");
          }
        }
      }
    } catch {}

    pendingCookRating = 0;
    pendingCookNote = "";
    renderRecipeCard();
    showToast("Logged recipe as cooked! 🍳");
  }

  setMode("card");
}

function setMode(mode) {
  const prevMode = currentMode;
  currentMode = mode === "cook" ? "cook" : "card";
  const cardView = document.getElementById("card-view");
  const wizardView = document.getElementById("wizard-view");
  const toggleBtn = document.getElementById("toggle-mode-btn");

  if (currentMode === "cook") {
    if (cardView) cardView.classList.add("hidden");
    if (wizardView) wizardView.classList.remove("hidden");
    if (toggleBtn) toggleBtn.textContent = "🍴 Back to Recipe Card";
    acquireCookingEnvironment();
    renderWizardStep();
  } else {
    stopSpeakingStep();
    if (prevMode === "cook") {
      releaseCookingEnvironment();
    }
    if (wizardView) wizardView.classList.add("hidden");
    if (cardView) cardView.classList.remove("hidden");
    if (toggleBtn) toggleBtn.textContent = "🔥 Start Cooking";
  }
}

async function initBrowserPage() {
  if (typeof document === "undefined" || !document.getElementById("app")) return;

  const params = new URLSearchParams(window.location.search);
  const initialMode = params.get("mode") || "card";

  if (typeof chrome !== "undefined" && chrome.storage) {
    try {
      const data = await chrome.storage.local.get([
        "stashActiveRecipe",
        "stashActiveRecipeItemId",
        "stashActiveRecipeMode",
        "cookingVoiceURI",
        "cookingAutoSpeak",
      ]);
      if (data.stashActiveRecipe) {
        currentRecipe = normalizeRecipe(data.stashActiveRecipe);
      }
      if (data.stashActiveRecipeItemId) {
        currentRecipeItemId = data.stashActiveRecipeItemId;
      }
      if (data.cookingVoiceURI) cookingVoiceURI = data.cookingVoiceURI;
      if (data.cookingAutoSpeak !== undefined) cookingAutoSpeak = !!data.cookingAutoSpeak;

      if (chrome.storage.sync) {
        const syncData = await chrome.storage.sync.get([
          "cookingVoiceURI",
          "cookingAutoSpeak",
        ]);
        if (syncData.cookingVoiceURI) cookingVoiceURI = syncData.cookingVoiceURI;
        if (syncData.cookingAutoSpeak !== undefined) {
          cookingAutoSpeak = !!syncData.cookingAutoSpeak;
        }
      }
    } catch {}
  }

  populateWizardVoices();
  if (typeof window !== "undefined" && window.speechSynthesis) {
    window.speechSynthesis.onvoiceschanged = populateWizardVoices;
  }

  const voiceSel = document.getElementById("wizard-voice-select");
  if (voiceSel) {
    voiceSel.addEventListener("change", async () => {
      cookingVoiceURI = voiceSel.value || "default";
      try {
        if (chrome && chrome.storage && chrome.storage.local) {
          await chrome.storage.local.set({ cookingVoiceURI });
        }
        if (chrome && chrome.storage && chrome.storage.sync) {
          await chrome.storage.sync.set({ cookingVoiceURI });
        }
      } catch {}
      if (isSpeakingStep || cookingAutoSpeak) {
        speakCurrentWizardStep();
      }
    });
  }

  const speakBtn = document.getElementById("wizard-speak-btn");
  if (speakBtn) {
    speakBtn.addEventListener("click", () => toggleSpeakWizardStep());
  }

  if (!currentRecipe) {
    const titleEl = document.getElementById("recipe-title");
    if (titleEl) titleEl.textContent = "No active recipe found.";
    return;
  }

  renderRecipeCard();
  setMode(initialMode);
  checkAndSetupStashButton();

  // Wire toolbar buttons
  const stashRecipeBtn = document.getElementById("stash-recipe-btn");
  if (stashRecipeBtn) {
    stashRecipeBtn.addEventListener("click", () => {
      stashCurrentRecipe();
    });
  }

  const toggleBtn = document.getElementById("toggle-mode-btn");
  if (toggleBtn) {
    toggleBtn.addEventListener("click", () => {
      setMode(currentMode === "cook" ? "card" : "cook");
    });
  }

  const copyIngBtn = document.getElementById("copy-ingredients-btn");
  if (copyIngBtn) {
    copyIngBtn.addEventListener("click", async () => {
      await navigator.clipboard.writeText(formatIngredientsPlaintext(currentRecipe));
      showToast("Copied ingredients to clipboard");
    });
  }

  const copyMdBtn = document.getElementById("copy-markdown-btn");
  if (copyMdBtn) {
    copyMdBtn.addEventListener("click", async () => {
      await navigator.clipboard.writeText(formatRecipeMarkdown(currentRecipe));
      showToast("Copied Markdown to clipboard");
    });
  }

  const printBtn = document.getElementById("print-btn");
  if (printBtn) {
    printBtn.addEventListener("click", () => window.print());
  }

  const resetBtn = document.getElementById("reset-checks-btn");
  if (resetBtn) {
    resetBtn.addEventListener("click", () => {
      checkedIngredients.clear();
      renderCardIngredients();
      renderWizardStep();
    });
  }

  const prevBtn = document.getElementById("wizard-prev-btn");
  if (prevBtn) {
    prevBtn.addEventListener("click", () => {
      if (currentStepIndex > 0) {
        currentStepIndex--;
        renderWizardStep();
      }
    });
  }

  const nextBtn = document.getElementById("wizard-next-btn");
  if (nextBtn) {
    nextBtn.addEventListener("click", () => {
      const steps = (currentRecipe && currentRecipe.instructions) || [];
      if (currentStepIndex < steps.length - 1) {
        currentStepIndex++;
        renderWizardStep();
      } else {
        finishCookingSession();
      }
    });
  }

  const logCookedCb = document.getElementById("wizard-log-cooked-cb");
  if (logCookedCb) {
    logCookedCb.addEventListener("change", () => {
      logCookedEnabled = Boolean(logCookedCb.checked);
      const detailsEl = document.getElementById("wizard-finish-log-details");
      if (detailsEl) detailsEl.classList.toggle("hidden", !logCookedEnabled);
    });
  }

  const ratingContainer = document.getElementById("wizard-rating-stars");
  if (ratingContainer) {
    ratingContainer.querySelectorAll(".star-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        const val = Number(btn.getAttribute("data-rating") || 0);
        pendingCookRating = pendingCookRating === val ? 0 : val;
        renderWizardRatingStars();
      });
    });
  }

  const cookNoteInput = document.getElementById("wizard-cook-note");
  if (cookNoteInput) {
    cookNoteInput.addEventListener("input", () => {
      pendingCookNote = cookNoteInput.value;
    });
  }

  // Hands-free keyboard navigation in Cooking Assistant Wizard
  document.addEventListener("keydown", (e) => {
    if (currentMode !== "cook") return;
    if (e.target && ["INPUT", "TEXTAREA"].includes(e.target.tagName)) return;

    const steps = (currentRecipe && currentRecipe.instructions) || [];
    if (e.key === " " || e.code === "Space") {
      e.preventDefault();
      if (e.shiftKey) {
        if (currentStepIndex > 0) {
          currentStepIndex--;
          renderWizardStep();
        }
      } else if (currentStepIndex < steps.length - 1) {
        currentStepIndex++;
        renderWizardStep();
      }
    } else if (e.key === "ArrowRight" || e.key === "ArrowDown") {
      e.preventDefault();
      if (currentStepIndex < steps.length - 1) {
        currentStepIndex++;
        renderWizardStep();
      }
    } else if (e.key === "ArrowLeft" || e.key === "ArrowUp") {
      e.preventDefault();
      if (currentStepIndex > 0) {
        currentStepIndex--;
        renderWizardStep();
      }
    } else if ((e.key === "s" || e.key === "S") && !e.metaKey && !e.ctrlKey && !e.altKey) {
      e.preventDefault();
      toggleSpeakWizardStep();
    } else if (e.key === "Escape") {
      e.preventDefault();
      setMode("card");
    }
  });

  // Re-acquire Screen Wake Lock if the tab returns to the foreground while still in Cook mode,
  // and release cooking environment cleanly if the tab/window is closed.
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible" && currentMode === "cook") {
      if (typeof navigator !== "undefined" && navigator.wakeLock && typeof navigator.wakeLock.request === "function") {
        if (!activeWakeLock) {
          navigator.wakeLock
            .request("screen")
            .then((lock) => {
              activeWakeLock = lock;
              lock.addEventListener("release", () => {
                activeWakeLock = null;
              });
            })
            .catch(() => {});
        }
      }
    }
  });

  window.addEventListener("beforeunload", () => {
    stopSpeakingStep();
    if (currentMode === "cook") {
      releaseCookingEnvironment();
    }
  });
}

if (typeof window !== "undefined") {
  initBrowserPage();
}

if (typeof module !== "undefined" && module.exports) {
  module.exports = {
    significantIngredientTokens,
    stepMentionsIngredient,
    matchedIngredientIndices,
    formatIngredientsPlaintext,
    formatRecipeMarkdown,
  };
}
