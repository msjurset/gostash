const pageTitle = document.getElementById("page-title");
const titleInput = pageTitle;
const pageUrl = document.getElementById("page-url");
const status = document.getElementById("status");
const tagsInput = document.getElementById("tags");
const notesInput = document.getElementById("notes");
const collectionSelect = document.getElementById("collection");
const stashBtn = document.getElementById("stash-btn");
const message = document.getElementById("message");
const tagDropdown = document.getElementById("tag-dropdown");
const searchInput = document.getElementById("search-input");
const searchResults = document.getElementById("search-results");
const stashView = document.getElementById("stash-view");
const searchView = document.getElementById("search-view");
const tagCloud = document.getElementById("tag-cloud");
const searchClear = document.getElementById("search-clear");
const snippetPreview = document.getElementById("snippet-preview");
const snippetText = document.getElementById("snippet-text");

const searchTagDropdown = document.getElementById("search-tag-dropdown");
const modeBtn = document.getElementById("mode-btn");

// View toggle (cloud / recent / frequent). One is visible at a
// time when the search input is empty; typing into the input
// switches to live search results regardless of which view is
// currently active.
const viewToggle = document.getElementById("view-toggle");
const recentList = document.getElementById("recent-list");
const frequentList = document.getElementById("frequent-list");
const VIEWS = ["cloud", "recent", "frequent"];
const VIEW_LABELS = {
  cloud:    "tag cloud",
  recent:   "recent",
  frequent: "frequent",
};
let currentView = "cloud";

let currentTab = null;
let defaultPageTitle = "";
let allTags = [];
let activeIndex = -1;
let searchTagActiveIndex = -1;
let existingItem = null;
let searchTimer = null;
let selectedText = "";
let tagJustAccepted = false;
let searchTagJustAccepted = false;
let detectedRecipe = null;
let activeModalRecipe = null;
let activeModalItem = null;

const recipeBanner = document.getElementById("recipe-banner");
const attachRecipeCb = document.getElementById("attach-recipe-cb");
const recipeBannerTitle = document.getElementById("recipe-banner-title");
const recipeBannerMeta = document.getElementById("recipe-banner-meta");
const bannerRecipeCardBtn = document.getElementById("banner-recipe-card-btn");
const bannerStartCookingBtn = document.getElementById("banner-start-cooking-btn");

const searchRecipeBar = document.getElementById("search-recipe-bar");
const searchRecipeTitle = document.getElementById("search-recipe-title");
const searchBarCardBtn = document.getElementById("search-bar-card-btn");
const searchBarCookBtn = document.getElementById("search-bar-cook-btn");

const recipeModal = document.getElementById("recipe-modal");
const recipeModalBody = document.getElementById("recipe-modal-body");
const recipeModalCookBtn = document.getElementById("recipe-modal-cook-btn");
const recipeModalPopoutBtn = document.getElementById("recipe-modal-popout-btn");
const recipeModalCloseBtn = document.getElementById("recipe-modal-close-btn");

// --- View toggle ---

let previousTabBeforeModal = "search";

function switchTab(target) {
  if (recipeModal) recipeModal.classList.add("hidden");
  document.body.classList.remove("recipe-modal-open");
  stashView.classList.toggle("hidden", target !== "stash");
  searchView.classList.toggle("hidden", target !== "search");

  if (target === "search") {
    modeBtn.classList.remove("back");
    modeBtn.title = "Add to your Stash";
    modeBtn.setAttribute("aria-label", "Add to your Stash");
    searchInput.focus();
    if (searchInput.value.trim().length === 0) {
      showBrowseView();
    }
  } else {
    modeBtn.classList.add("back");
    modeBtn.title = "Search your Stash";
    modeBtn.setAttribute("aria-label", "Search your Stash");
  }
}

modeBtn.addEventListener("click", () => {
  const inSearch = !searchView.classList.contains("hidden");
  switchTab(inSearch ? "stash" : "search");
});

// --- Init ---

async function init() {
  // Restore the last browse view so a returning user lands on
  // whatever they were using (cloud / recent / frequent).
  // Defaults to "cloud" if there's no saved preference yet.
  try {
    const stored = await chrome.storage.local.get(["stashLastBrowseView"]);
    if (stored.stashLastBrowseView && VIEWS.includes(stored.stashLastBrowseView)) {
      currentView = stored.stashLastBrowseView;
    }
  } catch {
    // Storage is unavailable in some sandboxed contexts — fall
    // through with the default.
  }

  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  currentTab = tab;
  // Render any per-site routing toggles applicable to this tab so
  // the user can pause auto-stash before doing a non-stash
  // download from a matched site.
  renderRoutingToggles(tab).catch(() => {});

  defaultPageTitle = tab.title || "Untitled";
  pageTitle.value = defaultPageTitle;
  pageUrl.textContent = tab.url || "";

  // Run DOM scraper to detect email metadata (captured_at)
  try {
    const scrape = await chrome.runtime.sendMessage({ type: "scrape_dom", tab });
    if (scrape && scrape.page_captured_at) {
      tab.captured_at = scrape.page_captured_at;
      status.textContent = "Email detected: " + new Date(scrape.page_captured_at).toLocaleString();
    }
  } catch (err) {
    // Non-fatal if scraper fails
  }

  // Grab selected text and live DOM recipe from the active tab
  try {
    if (tab.url && (tab.url.startsWith("http://") || tab.url.startsWith("https://"))) {
      const results = await chrome.scripting.executeScript({
        target: { tabId: tab.id },
        func: () => window.getSelection().toString(),
      });
      if (results && results[0] && results[0].result) {
        selectedText = results[0].result.trim();
        if (selectedText.length > 0) {
          snippetPreview.classList.remove("hidden");
          snippetText.textContent =
            selectedText.length > 300
              ? selectedText.substring(0, 300) + "..."
              : selectedText;
          stashBtn.textContent = "Stash Selection";
          defaultPageTitle = (tab.title || "Untitled") + " (selection)";
          pageTitle.value = defaultPageTitle;
        }
      }

      const recipeResults = await chrome.scripting.executeScript({
        target: { tabId: tab.id },
        func: extractRecipeFromPageDOM,
      });
      if (recipeResults && recipeResults[0] && recipeResults[0].result) {
        detectedRecipe = recipeResults[0].result;
      }
      if (!detectedRecipe && selectedText) {
        detectedRecipe = extractRecipeFromPlaintext(selectedText, tab.title, tab.url);
      }
    }
  } catch {
    // Content script injection may fail on restricted pages
  }

  // Check if already stashed
  try {
    const resp = await sendMessage({ action: "check_url", url: tab.url });
    if (resp.ok && resp.exists) {
      existingItem = resp.item;
      status.textContent = "Already stashed";
      status.className = "exists";
      stashBtn.textContent = "Update";

      // Pre-fill with existing data
      if (resp.item) {
        if (resp.item.title) {
          defaultPageTitle = resp.item.title;
          pageTitle.value = resp.item.title;
        }
        if (resp.item.tags && resp.item.tags.length > 0) {
          tagsInput.value = resp.item.tags.map((t) => t.name).join(", ");
        }
        if (resp.item.notes) {
          notesInput.value = resp.item.notes;
        }
        const existingRecipe =
          getRecipeFromItem(resp.item) ||
          extractRecipeFromPlaintext(resp.item.notes, resp.item.title, resp.item.url) ||
          extractRecipeFromPlaintext(resp.item.extracted_text, resp.item.title, resp.item.url);
        if (!detectedRecipe && existingRecipe) {
          detectedRecipe = existingRecipe;
        }
        if (detectedRecipe && !getRecipeFromItem(resp.item) && resp.item.id) {
          try {
            const up = await sendMessage({
              action: "save_recipe",
              item_id: resp.item.id,
              recipe: detectedRecipe,
              tags: ["recipe"],
            });
            if (up && up.ok && up.item) {
              existingItem = up.item;
            }
          } catch {}
        }
      }
    }
  } catch {
    showMessage("Cannot connect to stash. Is the native host installed?", "error");
    stashBtn.disabled = true;
    return;
  }

  if (detectedRecipe) {
    setupDetectedRecipeUI(detectedRecipe);
  }

  if (notesInput && !notesInput._recipeWatchAttached) {
    notesInput._recipeWatchAttached = true;
    notesInput.addEventListener("input", () => {
      if (!detectedRecipe) {
        const parsed = extractRecipeFromPlaintext(
          notesInput.value,
          titleInput.value || (currentTab && currentTab.title) || "Recipe",
          currentTab && currentTab.url ? currentTab.url : null
        );
        if (parsed) {
          setupDetectedRecipeUI(parsed);
        }
      }
    });
  }

  // Load tags for autocomplete
  try {
    const resp = await sendMessage({ action: "list_tags" });
    if (resp.ok && resp.tags) {
      allTags = resp.tags;
    }
  } catch {}

  // Load collections
  try {
    const resp = await sendMessage({ action: "list_collections" });
    if (resp.ok && resp.collections) {
      resp.collections.forEach((col) => {
        const option = document.createElement("option");
        option.value = col.name;
        option.textContent = col.name;
        collectionSelect.appendChild(option);
      });
    }
  } catch {}

  switchTab("search");
}

// --- Tag Autocomplete ---

function getCurrentTag() {
  const val = tagsInput.value;
  const cursor = tagsInput.selectionStart;
  const before = val.substring(0, cursor);
  const lastComma = before.lastIndexOf(",");
  return before.substring(lastComma + 1).trim();
}

function getExistingTags() {
  // Skip the tag at the cursor — it's mid-typed and shouldn't
  // be filtered out of its own suggestion list. Tags are
  // comma-separated; the cursor's current token is the segment
  // between the last comma before the cursor and the next comma
  // (or end of string). All other segments count as "already used".
  const val = tagsInput.value;
  const cursor = tagsInput.selectionStart;
  // Walk through the comma-separated segments, tracking each
  // segment's [start, end] range in the raw string.
  const result = [];
  let segmentStart = 0;
  for (let i = 0; i <= val.length; i++) {
    if (i === val.length || val[i] === ",") {
      const segmentEnd = i;
      const inCursorRange = cursor >= segmentStart && cursor <= segmentEnd;
      if (!inCursorRange) {
        const trimmed = val.substring(segmentStart, segmentEnd).trim().toLowerCase();
        if (trimmed) result.push(trimmed);
      }
      segmentStart = i + 1;
    }
  }
  return result;
}

function updateDropdown() {
  const current = getCurrentTag().toLowerCase();
  if (current.length === 0) {
    hideDropdown();
    return;
  }

  const existing = getExistingTags();
  const matches = allTags.filter(
    (t) =>
      t.name.toLowerCase().includes(current) &&
      !existing.includes(t.name.toLowerCase())
  );

  if (matches.length === 0) {
    hideDropdown();
    return;
  }

  tagDropdown.innerHTML = "";
  activeIndex = -1;

  matches.slice(0, 8).forEach((tag, i) => {
    const div = document.createElement("div");
    div.className = "tag-option";
    div.innerHTML = `<span class="tag-name">${escapeHtml(tag.name)}</span><span class="tag-count">${tag.count || 0}</span>`;
    div.addEventListener("mousedown", (e) => {
      e.preventDefault();
      selectTag(tag.name);
    });
    tagDropdown.appendChild(div);
  });

  tagDropdown.classList.remove("hidden");
}

function selectTag(name) {
  const val = tagsInput.value;
  const cursor = tagsInput.selectionStart;
  const before = val.substring(0, cursor);
  const after = val.substring(cursor);
  const lastComma = before.lastIndexOf(",");

  const prefix = lastComma >= 0 ? before.substring(0, lastComma + 1) + " " : "";
  const suffix = after.trimStart();
  const needsComma = suffix.length > 0 && !suffix.startsWith(",");

  tagsInput.value = prefix + name + (needsComma ? ", " : ", ") + suffix;
  tagsInput.focus();

  const newCursor = (prefix + name + ", ").length;
  tagsInput.setSelectionRange(newCursor, newCursor);

  hideDropdown();
}

function hideDropdown() {
  tagDropdown.classList.add("hidden");
  tagDropdown.innerHTML = "";
  activeIndex = -1;
}

tagsInput.addEventListener("focus", updateDropdown);
tagsInput.addEventListener("blur", () => {
  setTimeout(hideDropdown, 150);
});

tagsInput.addEventListener("keydown", (e) => {
  const options = tagDropdown.querySelectorAll(".tag-option");
  const dropdownVisible =
    !tagDropdown.classList.contains("hidden") && options.length > 0;

  if (dropdownVisible) {
    if (e.key === "Tab") {
      e.preventDefault();
      // First Tab selects index 0, subsequent Tabs advance
      activeIndex = activeIndex < 0 ? 0 : Math.min(activeIndex + 1, options.length - 1);
      updateActiveOption(options);
      // Preview the selection in the field
      previewTag(options[activeIndex].querySelector(".tag-name").textContent);
      return;
    }
    if (e.key === "ArrowDown" || (e.ctrlKey && e.code === "KeyJ")) {
      e.preventDefault();
      activeIndex = Math.min(activeIndex + 1, options.length - 1);
      updateActiveOption(options);
      previewTag(options[activeIndex].querySelector(".tag-name").textContent);
      return;
    }
    if (e.key === "ArrowUp" || (e.ctrlKey && e.code === "KeyK")) {
      e.preventDefault();
      activeIndex = Math.max(activeIndex - 1, 0);
      updateActiveOption(options);
      previewTag(options[activeIndex].querySelector(".tag-name").textContent);
      return;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      e.stopPropagation();
      if (activeIndex >= 0) {
        // User explicitly picked a suggestion via Tab / Arrow / Ctrl-J/K.
        selectTag(options[activeIndex].querySelector(".tag-name").textContent);
      } else {
        // No active navigation — the user typed text that happens to match
        // a suggestion as a substring (e.g. "ra" substringing "programming").
        // Commit what they typed verbatim as a new tag, preserving the
        // comma-separated pattern for adding more.
        const typed = getCurrentTag();
        if (typed.length === 0) return;
        selectTag(typed);
      }
      tagJustAccepted = true;
      return;
    }
    if (e.key === "Escape") {
      hideDropdown();
      return;
    }
  }

  // Enter when no dropdown: if we just accepted a tag, consume the first Enter
  if (e.key === "Enter" && tagJustAccepted) {
    e.preventDefault();
    e.stopPropagation();
    tagJustAccepted = false;
    return;
  }
});

// Preview a tag in the field without committing (no trailing comma yet)
function previewTag(name) {
  const val = tagsInput.value;
  const cursor = tagsInput.selectionStart;
  const before = val.substring(0, cursor);
  const after = val.substring(cursor);
  const lastComma = before.lastIndexOf(",");

  const prefix = lastComma >= 0 ? before.substring(0, lastComma + 1) + " " : "";
  const suffix = after.trimStart();

  tagsInput.value = prefix + name + (suffix.length > 0 ? ", " + suffix : "");
  const newCursor = (prefix + name).length;
  tagsInput.setSelectionRange(newCursor, newCursor);
}

// Reset accept flag on any input
tagsInput.addEventListener("input", () => {
  tagJustAccepted = false;
  updateDropdown();
});

function updateActiveOption(options) {
  options.forEach((opt, i) => {
    opt.classList.toggle("active", i === activeIndex);
  });
  if (activeIndex >= 0 && options[activeIndex]) {
    options[activeIndex].scrollIntoView({ block: "nearest" });
  }
}

// --- Stash ---

pageTitle.addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    stashBtn.click();
  }
});

stashBtn.addEventListener("click", async () => {
  if (!currentTab) return;

  stashBtn.disabled = true;
  stashBtn.textContent = existingItem ? "Updating..." : "Stashing...";

  const tags = tagsInput.value
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);

  const includeRecipe = Boolean(detectedRecipe && (!attachRecipeCb || attachRecipeCb.checked));
  if (includeRecipe && !tags.some((t) => t.toLowerCase() === "recipe")) {
    tags.push("recipe");
  }

  const isSnippet = selectedText.length > 0 && !existingItem;
  const action = existingItem ? "update_url" : isSnippet ? "stash_text" : "stash_url";
  const editedTitle = pageTitle.value.trim();
  const fallbackTitle = isSnippet ? (currentTab.title || "Untitled") + " (selection)" : (currentTab.title || "");
  const finalTitle = editedTitle || defaultPageTitle || fallbackTitle;
  const userTitle = editedTitle && editedTitle !== fallbackTitle ? editedTitle : "";

  const payload = isSnippet
    ? {
        action,
        text: selectedText,
        title: finalTitle,
        user_title: userTitle,
        tags,
        notes: notesInput.value.trim(),
        collection: collectionSelect.value,
        source_url: currentTab.url,
        captured_at: currentTab.captured_at,
        ...(includeRecipe ? { recipe: detectedRecipe } : {}),
      }
    : {
        action,
        url: currentTab.url,
        title: finalTitle,
        user_title: userTitle,
        tags,
        notes: notesInput.value.trim(),
        collection: collectionSelect.value,
        captured_at: currentTab.captured_at,
        ...(includeRecipe ? { recipe: detectedRecipe } : {}),
      };

  try {
    const resp = await sendMessage(payload);

    if (resp.ok) {
      showMessage(existingItem ? "Updated!" : "Stashed!", "success");
      stashBtn.textContent = existingItem ? "Updated" : "Stashed";
      setTimeout(() => window.close(), 800);
    } else {
      showMessage(resp.error || "Failed to stash", "error");
      stashBtn.disabled = false;
      stashBtn.textContent = "Stash It";
    }
  } catch (err) {
    showMessage(err.message, "error");
    stashBtn.disabled = false;
    stashBtn.textContent = "Stash It";
  }
});

// --- Search ---

// Detect if the cursor is inside a "tag:" token being typed
function getSearchTagPartial() {
  const val = searchInput.value;
  const cursor = searchInput.selectionStart;
  const before = val.substring(0, cursor);
  const match = before.match(/(?:^|\s)tag:(\S*)$/);
  return match ? match[1] : null;
}

function getExistingSearchTags() {
  // Skip the tag at the cursor — the user is mid-typing it, so it
  // doesn't count as "already used" and should still appear in
  // the suggestion list (matching the project's autocomplete
  // contract: "the word currently being edited does not count as
  // 'used'"). Without this guard, typing `tag:ra` excludes the
  // exact-match tag named `ra` from its own suggestion list.
  const val = searchInput.value;
  const cursor = searchInput.selectionStart;
  const tags = [];
  for (const m of val.matchAll(/tag:(\S+)/g)) {
    const tokenStart = m.index;
    const tokenEnd = m.index + m[0].length;
    if (cursor >= tokenStart && cursor <= tokenEnd) continue;
    tags.push(m[1].toLowerCase());
  }
  return tags;
}

function updateSearchTagDropdown() {
  const partial = getSearchTagPartial();
  if (partial === null) {
    hideSearchTagDropdown();
    return;
  }

  const existing = getExistingSearchTags();
  const lowerPartial = partial.toLowerCase();
  const matches = allTags.filter(
    (t) =>
      t.name.toLowerCase().includes(lowerPartial) &&
      !existing.includes(t.name.toLowerCase())
  );

  if (matches.length === 0) {
    hideSearchTagDropdown();
    return;
  }

  searchTagDropdown.innerHTML = "";
  searchTagActiveIndex = -1;

  // Cap at 30 — enough to scroll through and find anything in
  // a library with ~hundreds of tags, but bounded so the dropdown
  // doesn't grow unbounded.
  matches.slice(0, 30).forEach((tag) => {
    const div = document.createElement("div");
    div.className = "tag-option";
    div.innerHTML = `<span class="tag-name">${escapeHtml(tag.name)}</span><span class="tag-count">${tag.count || 0}</span>`;
    div.addEventListener("mousedown", (e) => {
      e.preventDefault();
      selectSearchTag(tag.name);
    });
    searchTagDropdown.appendChild(div);
  });

  searchTagDropdown.classList.remove("hidden");
}

function selectSearchTag(name) {
  const val = searchInput.value;
  const cursor = searchInput.selectionStart;
  const before = val.substring(0, cursor);
  const after = val.substring(cursor);

  // Find the start of the "tag:" token
  const match = before.match(/(^|\s)tag:\S*$/);
  if (!match) return;

  const tokenStart = before.length - match[0].length + match[1].length;
  const prefix = val.substring(0, tokenStart);
  const suffix = after.replace(/^\S*/, ""); // consume any remaining partial after cursor

  searchInput.value = prefix + "tag:" + name + " " + suffix.trimStart();
  searchInput.focus();

  const newCursor = (prefix + "tag:" + name + " ").length;
  searchInput.setSelectionRange(newCursor, newCursor);

  hideSearchTagDropdown();

  // Trigger search with updated query
  clearTimeout(searchTimer);
  const query = searchInput.value.trim();
  if (query.length > 0) {
    hideBrowseViews();
    searchTimer = setTimeout(() => doSearch(query), 200);
  }
}

function hideSearchTagDropdown() {
  searchTagDropdown.classList.add("hidden");
  searchTagDropdown.innerHTML = "";
  searchTagActiveIndex = -1;
}

function updateActiveSearchTagOption() {
  const options = searchTagDropdown.querySelectorAll(".tag-option");
  options.forEach((opt, i) => {
    opt.classList.toggle("active", i === searchTagActiveIndex);
  });
  if (searchTagActiveIndex >= 0 && options[searchTagActiveIndex]) {
    options[searchTagActiveIndex].scrollIntoView({ block: "nearest" });
  }
}

searchInput.addEventListener("input", () => {
  searchTagJustAccepted = false;
  clearTimeout(searchTimer);
  const query = searchInput.value.trim();
  searchClear.classList.toggle("hidden", query.length === 0);

  // As soon as the field has any text, get the browse panes
  // (cloud / recent / frequent) out of the way. The bug fix: the
  // tag: autocomplete branch below used to return early, so the
  // history pane stayed stacked above live search results.
  if (query.length > 0) {
    hideBrowseViews();
  }

  // Check for tag: autocomplete first
  if (getSearchTagPartial() !== null) {
    updateSearchTagDropdown();
    // Still run the live search underneath the tag dropdown so
    // results refresh even while the user is mid-tag-completion.
    searchTimer = setTimeout(() => doSearch(query), 200);
    return;
  }
  hideSearchTagDropdown();

  if (query.length === 0) {
    showBrowseView();
    return;
  }
  searchTimer = setTimeout(() => doSearch(query), 200);
});

searchInput.addEventListener("keydown", (e) => {
  const options = searchTagDropdown.querySelectorAll(".tag-option");
  const dropdownVisible =
    !searchTagDropdown.classList.contains("hidden") && options.length > 0;

  if (dropdownVisible) {
    if (e.key === "Tab") {
      e.preventDefault();
      searchTagActiveIndex =
        searchTagActiveIndex < 0
          ? 0
          : Math.min(searchTagActiveIndex + 1, options.length - 1);
      updateActiveSearchTagOption();
      previewSearchTag(
        options[searchTagActiveIndex].querySelector(".tag-name").textContent
      );
      return;
    }
    if (e.key === "ArrowDown" || (e.ctrlKey && e.code === "KeyJ")) {
      e.preventDefault();
      searchTagActiveIndex = Math.min(
        searchTagActiveIndex + 1,
        options.length - 1
      );
      updateActiveSearchTagOption();
      previewSearchTag(
        options[searchTagActiveIndex].querySelector(".tag-name").textContent
      );
      return;
    }
    if (e.key === "ArrowUp" || (e.ctrlKey && e.code === "KeyK")) {
      e.preventDefault();
      searchTagActiveIndex = Math.max(searchTagActiveIndex - 1, 0);
      updateActiveSearchTagOption();
      previewSearchTag(
        options[searchTagActiveIndex].querySelector(".tag-name").textContent
      );
      return;
    }
    if (e.key === "Enter") {
      if (searchTagActiveIndex >= 0) {
        // User explicitly picked a suggestion via Tab / Arrow / Ctrl-J/K.
        e.preventDefault();
        selectSearchTag(
          options[searchTagActiveIndex].querySelector(".tag-name").textContent
        );
        searchTagJustAccepted = true;
        return;
      }
      // No active navigation — let the typed query stand and fall through
      // to whatever runs the search. Don't rewrite the user's text to a
      // substring-match they never asked for.
      hideSearchTagDropdown();
      // fallthrough to default Enter behavior
    }
    if (e.key === "Escape") {
      hideSearchTagDropdown();
      return;
    }
  }

  // Enter when no dropdown: if we just accepted a tag, consume the first Enter
  if (e.key === "Enter" && searchTagJustAccepted) {
    e.preventDefault();
    searchTagJustAccepted = false;
    return;
  }
});

// Preview a search tag in the field without committing
function previewSearchTag(name) {
  const val = searchInput.value;
  const cursor = searchInput.selectionStart;
  const before = val.substring(0, cursor);
  const after = val.substring(cursor);

  const match = before.match(/(^|\s)tag:\S*$/);
  if (!match) return;

  const tokenStart = before.length - match[0].length + match[1].length;
  const prefix = val.substring(0, tokenStart);
  const suffix = after.replace(/^\S*/, "");

  searchInput.value = prefix + "tag:" + name + suffix;
  const newCursor = (prefix + "tag:" + name).length;
  searchInput.setSelectionRange(newCursor, newCursor);
}

searchInput.addEventListener("blur", () => {
  setTimeout(hideSearchTagDropdown, 150);
});

searchClear.addEventListener("click", () => {
  searchInput.value = "";
  searchClear.classList.add("hidden");
  hideSearchTagDropdown();
  showBrowseView();
  searchInput.focus();
});

/// Hide all three browse-view containers (cloud / recent /
/// frequent). Called whenever a live search is about to render
/// results so the panes don't stack on top of each other.
function hideBrowseViews() {
  tagCloud.classList.add("hidden");
  recentList.classList.add("hidden");
  frequentList.classList.add("hidden");
}

/// Render the browse-view container that matches the current
/// view setting (cloud / recent / frequent). Hides the search-
/// results pane since the user just cleared the input.
function showBrowseView() {
  searchResults.innerHTML = "";
  // Hide all three, then unhide the one we want.
  tagCloud.classList.add("hidden");
  recentList.classList.add("hidden");
  frequentList.classList.add("hidden");
  switch (currentView) {
    case "recent":
      recentList.classList.remove("hidden");
      loadHistory("recent");
      break;
    case "frequent":
      frequentList.classList.remove("hidden");
      loadHistory("frequent");
      break;
    default:
      tagCloud.classList.remove("hidden");
      if (tagCloud.children.length === 0) loadTagCloud();
  }
  updateViewToggleUI();
}

/// Refresh the toggle button's icon + tooltip based on the
/// current view. Tooltip describes the NEXT view the click will
/// switch to, mirroring how the macOS Photos picker reads.
function updateViewToggleUI() {
  viewToggle.classList.remove("view-cloud", "view-recent", "view-frequent");
  viewToggle.classList.add("view-" + currentView);
  const i = VIEWS.indexOf(currentView);
  const next = VIEWS[(i + 1) % VIEWS.length];
  viewToggle.title = `Show ${VIEW_LABELS[next]}`;
  viewToggle.setAttribute("aria-label", `Show ${VIEW_LABELS[next]}`);
}

/// Cycle: cloud → recent → frequent → cloud. Persists the new
/// view to chrome.storage.local so the next popup open lands on
/// the same one.
viewToggle.addEventListener("click", () => {
  const i = VIEWS.indexOf(currentView);
  currentView = VIEWS[(i + 1) % VIEWS.length];
  chrome.storage.local.set({ stashLastBrowseView: currentView });
  showBrowseView();
});

/// Load Recent or Frequent rollup from the native host and
/// render it into the matching pane. Empty result → "No history
/// yet" placeholder.
async function loadHistory(sort) {
  const pane = sort === "frequent" ? frequentList : recentList;
  pane.innerHTML = `<div class="empty">Loading…</div>`;
  try {
    const resp = await sendMessage({
      action: "search_history_list",
      sort,
      limit: 30,
    });
    if (!resp || !resp.ok) {
      pane.innerHTML = `<div class="empty">${escapeHtml(resp?.error || "Failed to load")}</div>`;
      return;
    }
    const entries = resp.history || [];
    if (entries.length === 0) {
      pane.innerHTML = `<div class="empty">No saved searches yet — click a result to record one.</div>`;
      return;
    }
    pane.innerHTML = "";
    for (const entry of entries) {
      const row = document.createElement("div");
      row.className = "history-row";
      row.innerHTML =
        `<span class="row-query"></span>` +
        `<span class="row-meta">${entry.count}×</span>`;
      row.querySelector(".row-query").textContent = entry.query;
      row.addEventListener("click", () => {
        // Click on a history row = re-run that search. Repopulate
        // the input, then dispatch the same search path live
        // search uses. Won't double-record — the record happens
        // only when the user clicks a RESULT, not a history row.
        searchInput.value = entry.query;
        searchClear.classList.remove("hidden");
        hideBrowseViews();
        doSearch(entry.query);
      });
      pane.appendChild(row);
    }
  } catch (err) {
    pane.innerHTML = `<div class="empty">${escapeHtml(err.message)}</div>`;
  }
}

async function loadRecent() {
  try {
    // No limit — show every match. The popup pane scrolls if the
    // list is long; the user explicitly opted out of capping.
    const resp = await sendMessage({ action: "search", query: "", limit: 100000 });
    if (resp.ok) {
      renderResults(resp.items || [], "Recent items");
    }
  } catch {}
}

async function doSearch(query) {
  try {
    const resp = await sendMessage({ action: "search", query, limit: 100000 });
    if (resp.ok) {
      renderResults(resp.items || [], "No results found");
    }
  } catch (err) {
    searchResults.innerHTML = `<div class="empty">${escapeHtml(err.message)}</div>`;
  }
}

function renderResults(items, emptyText) {
  searchResults.innerHTML = "";

  if (items.length === 0) {
    searchResults.innerHTML = `<div class="empty">${escapeHtml(emptyText)}</div>`;
    return;
  }

  items.forEach((item) => {
    const el = document.createElement("a");
    el.className = "search-item";
    el.href = item.url || "#";
    el.addEventListener("click", (e) => {
      e.preventDefault();
      // Record the search criteria at click time — the user has
      // committed to this result, so the query in the field is
      // worth remembering for Recent / Frequent. Fire-and-forget;
      // failure is non-fatal and we never want to block opening
      // the link.
      const committed = searchInput.value.trim();
      if (committed) {
        sendMessage({
          action: "search_history_record",
          query: committed,
          item_id: item.id,
        }).catch(() => {});
      }
      if (item.url) {
        chrome.tabs.create({ url: item.url });
        window.close();
      }
    });

    let html = `<span class="search-item-title">${escapeHtml(item.title)}`;
    if (item.type && item.type !== "link") {
      html += `<span class="search-item-type">${escapeHtml(item.type)}</span>`;
    }
    html += `</span>`;

    if (item.url) {
      html += `<span class="search-item-url">${escapeHtml(item.url)}</span>`;
    }

    if (item.tags && item.tags.length > 0) {
      html += `<span class="search-item-tags">`;
      item.tags.forEach((t) => {
        html += `<span class="search-item-tag">${escapeHtml(t.name)}</span>`;
      });
      html += `</span>`;
    }

    el.innerHTML = html;

    const storedRecipe = getRecipeFromItem(item);
    const itemRecipe =
      storedRecipe ||
      extractRecipeFromPlaintext(item.notes, item.title, item.url) ||
      extractRecipeFromPlaintext(item.extracted_text, item.title, item.url);
    if (itemRecipe) {
      const ensureRecipeSaved = () => {
        if (!storedRecipe && item.id) {
          sendMessage({
            action: "save_recipe",
            item_id: item.id,
            recipe: itemRecipe,
            tags: ["recipe"],
          }).catch(() => {});
        }
      };

      const actionsRow = document.createElement("span");
      actionsRow.className = "search-item-recipe-actions";

      const cardPill = document.createElement("button");
      cardPill.type = "button";
      cardPill.className = "recipe-pill-btn";
      const ingCount = (itemRecipe.ingredients || []).length;
      const stepCount = (itemRecipe.instructions || []).length;
      cardPill.textContent = `🍴 Recipe Card (${ingCount} ing • ${stepCount} steps)`;
      cardPill.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        ensureRecipeSaved();
        openInlineRecipeModal(itemRecipe, item);
      });

      const cookPill = document.createElement("button");
      cookPill.type = "button";
      cookPill.className = "recipe-pill-btn primary";
      cookPill.textContent = "🔥 Start Cooking";
      cookPill.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        ensureRecipeSaved();
        openFullRecipeTab(itemRecipe, "cook", item);
      });

      actionsRow.appendChild(cardPill);
      actionsRow.appendChild(cookPill);
      el.appendChild(actionsRow);
    }

    searchResults.appendChild(el);
  });
}

// --- Tag Cloud ---

async function loadTagCloud() {
  try {
    const resp = await sendMessage({ action: "list_tags" });
    if (resp.ok && resp.tags && resp.tags.length > 0) {
      renderTagCloud(resp.tags);
    } else {
      tagCloud.innerHTML = '<div class="empty">No tags yet</div>';
    }
  } catch (err) {
    tagCloud.innerHTML = `<div class="empty">${escapeHtml(err.message)}</div>`;
  }
}

function renderTagCloud(tags) {
  tagCloud.innerHTML = "";

  // Sort alphabetically
  const sorted = [...tags].sort((a, b) => a.name.localeCompare(b.name));

  // Compute size tiers based on count distribution
  const counts = sorted.map((t) => t.count || 0);
  const maxCount = Math.max(...counts);
  const minCount = Math.min(...counts);
  const range = maxCount - minCount || 1;

  sorted.forEach((tag, i) => {
    const el = document.createElement("span");
    const tier = Math.ceil(((tag.count - minCount) / range) * 4) + 1;
    el.className = `cloud-tag size-${Math.min(tier, 5)}`;
    el.textContent = tag.name;
    el.addEventListener("click", () => {
      searchInput.value = `tag:${tag.name}`;
      searchClear.classList.remove("hidden");
      hideBrowseViews();
      doSearch(`tag:${tag.name}`);
    });
    tagCloud.appendChild(el);

    if (i < sorted.length - 1) {
      const sep = document.createElement("span");
      sep.className = "cloud-sep";
      sep.textContent = ", ";
      tagCloud.appendChild(sep);
    }
  });
}

// --- Helpers ---

function sendMessage(payload) {
  return new Promise((resolve, reject) => {
    chrome.runtime.sendMessage({ type: "native", payload }, (response) => {
      if (chrome.runtime.lastError) {
        reject(new Error(chrome.runtime.lastError.message));
      } else {
        resolve(response);
      }
    });
  });
}

function showMessage(text, type) {
  message.textContent = text;
  message.className = type;
}

function escapeHtml(str) {
  if (!str) return "";
  return str.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

// Keyboard: Enter to stash (only when no dropdown active and on stash view)
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && recipeModal && !recipeModal.classList.contains("hidden")) {
    e.preventDefault();
    closeInlineRecipeModal();
    return;
  }
  if (
    e.key === "Enter" &&
    !e.shiftKey &&
    !stashBtn.disabled &&
    activeIndex < 0 &&
    !tagJustAccepted &&
    !stashView.classList.contains("hidden") &&
    tagDropdown.classList.contains("hidden") &&
    (!recipeModal || recipeModal.classList.contains("hidden"))
  ) {
    stashBtn.click();
  }
});

// Per-site routing toggles. Reads the download-rules list from
// chrome.storage.sync, finds the subset that matches the active
// tab's host, and renders one checkbox per match in the popup's
// routing section. Toggling persists immediately back to storage;
// background.js picks it up via storage.onChanged with no reload.
//
// Default-hidden: when nothing matches the current tab, the
// section stays out of the way so the popup is unchanged for
// most sites.
async function renderRoutingToggles(tab) {
  const section = document.getElementById("routing-section");
  const list = document.getElementById("routing-list");
  if (!section || !list || !tab || !tab.url) return;

  let host = "";
  try { host = new URL(tab.url).hostname; } catch { return; }

  const { downloadRules } = await chrome.storage.sync.get("downloadRules");
  const rules = Array.isArray(downloadRules) ? downloadRules : [];
  const matched = rules.filter((r) => routingHostMatches(host, r.hostPattern));
  if (matched.length === 0) {
    section.classList.add("hidden");
    return;
  }

  list.innerHTML = "";
  for (const rule of matched) {
    const row = document.createElement("label");
    row.className = "routing-row";
    const cb = document.createElement("input");
    cb.type = "checkbox";
    cb.checked = rule.enabled !== false;
    cb.addEventListener("change", async () => {
      rule.enabled = cb.checked;
      const { downloadRules } = await chrome.storage.sync.get("downloadRules");
      const all = Array.isArray(downloadRules) ? downloadRules : [];
      const idx = all.findIndex((r) => r.id === rule.id);
      if (idx >= 0) {
        all[idx] = { ...all[idx], enabled: cb.checked };
        await chrome.storage.sync.set({ downloadRules: all });
      }
      // Update the inline status line so the user gets feedback.
      hint.textContent = cb.checked
        ? `Auto-stashing to ${rule.subdir}/`
        : `Paused — downloads land in default ~/Downloads/`;
      hint.classList.toggle("muted", !cb.checked);
    });
    const text = document.createElement("span");
    text.className = "routing-name";
    text.textContent = rule.name || rule.hostPattern || "Unnamed rule";
    const hint = document.createElement("span");
    hint.className = "routing-hint";
    if (cb.checked) {
      hint.textContent = `Auto-stashing to ${rule.subdir}/`;
    } else {
      hint.textContent = `Paused — downloads land in default ~/Downloads/`;
      hint.classList.add("muted");
    }
    row.appendChild(cb);
    row.appendChild(text);
    row.appendChild(hint);
    list.appendChild(row);
  }
  section.classList.remove("hidden");
}

// Mirror of background.js's hostMatchesPattern. Kept local to
// avoid a module import — the popup runs in its own document
// context and bundling for one helper isn't worth it.
function routingHostMatches(host, pattern) {
  if (!host || !pattern) return false;
  const h = host.toLowerCase();
  const p = pattern.toLowerCase().trim();
  if (!p) return false;
  const suffix = p.startsWith("*.") ? p.slice(1) : p;
  if (suffix.startsWith(".")) return h === suffix.slice(1) || h.endsWith(suffix);
  return h === suffix || h.endsWith("." + suffix);
}

// --- Recipe Extraction & UI ---

function normalizeRecipeObject(r) {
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
          typeof i === "string" ? { text: i, section: null } : { text: i.text || "", section: i.section || null }
        )
      : [],
    instructions: Array.isArray(r.instructions)
      ? r.instructions.map((s, idx) =>
          typeof s === "string"
            ? { stepNumber: idx + 1, title: null, text: s, section: null }
            : {
                stepNumber: s.stepNumber || s.step_number || idx + 1,
                title: s.title || null,
                text: s.text || "",
                section: s.section || null,
              }
        )
      : [],
  };
}

function getRecipeFromItem(item) {
  if (!item || !item.metadata) return null;
  let meta = item.metadata;
  if (typeof meta === "string") {
    try {
      meta = JSON.parse(meta);
    } catch {
      return null;
    }
  }
  if (meta && meta.recipe && typeof meta.recipe === "object") {
    return normalizeRecipeObject(meta.recipe);
  }
  return null;
}

function extractRecipeFromPlaintext(rawText, fallbackTitle = "Recipe", sourceUrl = null) {
  if (!rawText || typeof rawText !== "string") return null;
  const lines = rawText
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
  if (lines.length < 3) return null;

  const ingHeaderRe =
    /^(?:#+\s*|\*\*|__)?(?:ingredients(?:\s*(?:\([^)]*\)|for\b[^:]*|-.*))?|what you(?:'ll)? need(?:\s*\([^)]*\))?|shopping list(?:\s*\([^)]*\))?)(?:\*\*|__)?\s*:?\s*$/i;
  const instHeaderRe =
    /^(?:#+\s*|\*\*|__)?(?:(?:quick|easy|simple|step-by-step)\s+)?(?:instructions|directions|method|preparation|steps|procedure|how to make(?:\s+[^:]*)?)(?:\s*\([^)]*\))?(?:\*\*|__)?\s*:?\s*$/i;
  const stopHeaderRe =
    /^(?:#+\s*|\*\*|__)?(?:notes|recipe notes|chef'?s notes|nutrition(?:\s+facts|\s+info(?:rmation)?)?|serving ideas|serving suggestions|ways to serve|to serve|tips(?:\s*(?:and|&|\/)\s*variations)?|variations|substitutions|storage|make[- ]ahead|close\s*\/\s*call to action|call to action|video|comments|leave a (?:reply|comment)|did you make this)(?:\*\*|__)?\s*:?\s*$/i;
  const bulletRe = /^(?:[-*•◦▪▫▢]|\[\s*[xX]?\s*\])\s*/;
  const bulletLineRe = /^(?:[-*•◦▪▫▢]|\[\s*[xX]?\s*\])\s+/;
  const stepPrefixRe = /^(?:step\s*\d+[\s:.\-)+]*|\d+\s*[.\)\-:]\s*|\d+\s+)\s*/i;
  const numberedStepLineRe =
    /^(?:step\s*\d+[\s:.\-)+]+|\d+\s*[.\)\-:]\s+|\d+\s+(?:put|add|stir|mix|whisk|combine|beat|fold|knead|roll|cut|transfer|bake|cook|heat|preheat|melt|saute|sauté|simmer|boil|bring|pour|season|toss|serve|place|arrange|sprinkle|drizzle|garnish|remove|let|cool|chill|refrigerate|freeze|cover|uncover|drain|rinse|peel|chop|dice|slice|mince|grate|mash|puree|purée|blend|process|rub|brush|coat|dredge|fry|sear|brown|roast|broil|grill|steam|poach|marinate|soak|dissolve|reduce|thicken|strain|sift|grease|line|butter|flour|working|meanwhile|in|using|once|when|gradually|slowly|carefully)\b)\S*/i;
  const measuredIngLineRe =
    /^(?:[-*•◦▪▫▢]\s*)?(?:(?:about|approx\.?|approximately)\s+)?(?:(?:\d+\s+)?\d+\/\d+|\d+(?:\.\d+)?(?:\s*[-–]\s*\d+(?:\.\d+)?)?|[½⅓⅔¼¾⅛⅜⅝⅞]+|\d+\s*[½⅓⅔¼¾⅛⅜⅝⅞]|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|a|an)\s*(?:\([^)]+\)\s*)?(?:cups?|c\.|tbsp\.?|tablespoons?|tsp\.?|teaspoons?|oz\.?|ounces?|lbs?\.?|pounds?|g|grams?|kg|ml|l|liters?|pinch(?:es)?|dash(?:es)?|cloves?|cans?|slices?|pieces?|stalks?|bunches?|heads?|sprigs?|packages?|pkgs?|jars?|bottles?|boxes?|bags?|sticks?|ears?|fillets?|breasts?|thighs?|medium|large|small|fresh|whole|eggs?|egg\s+yolks?|egg\s+whites?|lemons?|limes?|oranges?|onions?|shallots?|avocados?|apples?|bananas?|potatoes?|sweet\s+potatoes?|carrots?|peppers?|jalape[ñn]os?|chil(?:i|e|ies)|tomatoes?|cucumbers?|zucchinis?|tortillas?|rolls?|buns?|bay\s+lea(?:f|ves))\b/i;
  const saltOrOptionalRe =
    /^(?:[-*•◦▪▫▢]\s*)?(?:(?:kosher\s+|sea\s+|fine\s+|coarse\s+|flaky\s+)?salt(?:\s+and\s+(?:(?:freshly\s+ground|cracked|coarse)\s+)?(?:black\s+|white\s+)?pepper)?\b|freshly\s+ground\s+(?:black\s+)?pepper\b|optional\s*:|to taste\b|for\s+(?:serving|garnish|dusting|greasing|the\s+pan)\b|cooking\s+spray\b|(?:extra-virgin\s+)?olive\s+oil\b|vegetable\s+oil\b|canola\s+oil\b|melted\s+butter\b|water\b)/i;
  const ingContinuationStartRe =
    /^(?:\([^)]*\)|or\b|and\b|plus\b|to\s+taste\b|for\s+(?:dusting|sprinkling|serving|garnish|greasing|the\s+pan|rolling)\b|extra\b|more\b|divided\b|optional\b|at\s+room\s+temperature\b|room\s+temperature\b|softened\b|melted\b|diced\b|chopped\b|minced\b|sliced\b|grated\b|shredded\b|beaten\b|peeled\b|seeded\b|halved\b|quartered\b|rinsed\b|drained\b|undrained\b|packed\b|sifted\b|trimmed\b|scrubbed\b|cored\b|pitted\b|crushed\b|toasted\b|warmed\b|chilled\b|thawed\b|cut\s+into\b|broken\s+into\b|torn\s+into\b|such\s+as\b|preferably\b|see\s+note\b|if\s+desired\b|if\s+using\b|adjusted\b)/i;
  const ingPrevContinuationEndRe =
    /(?:\b(?:plus|and|or|with|into|for|of|to|from|in|on|at|as|about|approx\.?)|[,\/\-&])$/i;

  function isIngredientContinuation(prevText, rawCandidate, cleanedCandidate) {
    if (bulletLineRe.test(rawCandidate)) return false;
    const openParens = (prevText.match(/\(/g) || []).length;
    const closeParens = (prevText.match(/\)/g) || []).length;
    if (openParens > closeParens || ingPrevContinuationEndRe.test(prevText)) return true;
    if (measuredIngLineRe.test(rawCandidate) || saltOrOptionalRe.test(rawCandidate)) return false;
    return ingContinuationStartRe.test(cleanedCandidate);
  }

  let mode = "preamble";
  let currentSection = null;
  let detectedTitle = null;
  let hasExplicitHeadingTitle = false;
  const descriptionLines = [];
  let ingredients = [];
  let instructions = [];
  let stepNum = 1;
  let instructionsUseNumberedSteps = false;

  for (const line of lines) {
    const headerClean = line.replace(/^[#*_\-•▪◦▢▫:\s]+|[#*_\-•▪◦▢▫:\s]+$/g, "").trim();

    if (ingHeaderRe.test(line)) {
      mode = "ing";
      currentSection = null;
      continue;
    }
    if (instHeaderRe.test(line)) {
      mode = "inst";
      currentSection = null;
      continue;
    }
    if (stopHeaderRe.test(line)) {
      if (ingredients.length > 0 && instructions.length > 0) {
        mode = "stop";
        continue;
      }
    }

    if (mode === "preamble") {
      if (line.startsWith("#") && !hasExplicitHeadingTitle && headerClean) {
        detectedTitle = headerClean;
        hasExplicitHeadingTitle = true;
      } else if (!detectedTitle && line.length <= 70 && !line.endsWith(".") && !line.endsWith("!") && !line.startsWith("#")) {
        detectedTitle = headerClean;
      } else if (descriptionLines.length < 2 && line.length > 20 && line.length < 280 && !line.startsWith("#")) {
        descriptionLines.push(line);
      }
    } else if (mode === "ing") {
      if (ingredients.length >= 2 && numberedStepLineRe.test(line) && !measuredIngLineRe.test(line)) {
        mode = "inst";
        currentSection = null;
        instructionsUseNumberedSteps = true;
        const cleaned = line.replace(bulletRe, "").replace(stepPrefixRe, "").trim();
        if (cleaned.length >= 8) {
          instructions.push({ stepNumber: stepNum++, title: null, text: cleaned, section: null });
        }
        continue;
      }
      const lower = line.toLowerCase();
      if (
        (lower.startsWith("for ") || line.endsWith(":") || line.startsWith("###")) &&
        line.length < 45 &&
        !/\d/.test(line) &&
        !lower.startsWith("optional:")
      ) {
        currentSection = headerClean;
        continue;
      }
      const cleaned = line.replace(bulletRe, "").trim();
      if (cleaned && cleaned.length < 200 && !cleaned.startsWith("![")) {
        const lastIng = ingredients[ingredients.length - 1];
        if (lastIng && lastIng.section === currentSection && isIngredientContinuation(lastIng.text, line, cleaned)) {
          lastIng.text = `${lastIng.text} ${cleaned}`.trim();
        } else {
          ingredients.push({ text: cleaned, section: currentSection });
        }
      }
    } else if (mode === "inst") {
      if (line.startsWith("![")) continue;
      const lower = line.toLowerCase();
      if (
        (lower.startsWith("for ") || (line.endsWith(":") && line.length < 40) || line.startsWith("###")) &&
        !/\d/.test(line)
      ) {
        currentSection = headerClean;
        continue;
      }
      const isNumberedStep = numberedStepLineRe.test(line);
      const isBulletedStep = bulletLineRe.test(line);
      if (isNumberedStep) instructionsUseNumberedSteps = true;
      const lastInst = instructions[instructions.length - 1];
      if (!isNumberedStep && !isBulletedStep && lastInst && lastInst.section === currentSection) {
        const prevEndsSentence = /[.!?"”]$/.test(lastInst.text);
        if (instructionsUseNumberedSteps || !prevEndsSentence) {
          lastInst.text = `${lastInst.text} ${line.trim()}`.trim();
          continue;
        }
      }
      const cleaned = line.replace(bulletRe, "").replace(stepPrefixRe, "").trim();
      if (cleaned.length >= 8) {
        instructions.push({ stepNumber: stepNum++, title: null, text: cleaned, section: currentSection });
      }
    }
  }

  if (ingredients.length < 2 || instructions.length < 1) {
    const fallbackIngs = [];
    const fallbackInsts = [];
    let fStep = 1;
    let seenStep = false;
    for (const line of lines) {
      if (line.startsWith("![")) continue;
      if (stopHeaderRe.test(line) && fallbackIngs.length >= 2 && fallbackInsts.length >= 1) break;
      if (numberedStepLineRe.test(line) && (!measuredIngLineRe.test(line) || seenStep || fallbackIngs.length >= 2)) {
        seenStep = true;
        const cleaned = line.replace(bulletRe, "").replace(stepPrefixRe, "").trim();
        if (cleaned.length >= 8) {
          fallbackInsts.push({ stepNumber: fStep++, title: null, text: cleaned, section: null });
        }
        continue;
      }
      if (!seenStep && (measuredIngLineRe.test(line) || saltOrOptionalRe.test(line))) {
        const cleaned = line.replace(bulletRe, "").trim();
        if (cleaned && cleaned.length < 180) {
          fallbackIngs.push({ text: cleaned, section: null });
        }
      }
    }
    if (fallbackIngs.length >= 2 && fallbackInsts.length >= 1) {
      ingredients = fallbackIngs;
      instructions = fallbackInsts;
    }
  }

  if (ingredients.length >= 2 && instructions.length >= 1) {
    return normalizeRecipeObject({
      title: (fallbackTitle && fallbackTitle.trim()) || detectedTitle || "Recipe",
      description: descriptionLines.length > 0 ? descriptionLines.join(" ") : null,
      sourceUrl: sourceUrl || null,
      ingredients,
      instructions,
    });
  }
  return null;
}

let autoAddedRecipeTag = false;

function setupDetectedRecipeUI(recipe) {
  if (!recipe) return;
  recipe = normalizeRecipeObject(recipe);
  if (!recipe.sourceUrl && currentTab && currentTab.url) {
    recipe.sourceUrl = currentTab.url;
  }
  detectedRecipe = recipe;
  const ingCount = (recipe.ingredients || []).length;
  const stepCount = (recipe.instructions || []).length;
  const metaParts = [`${ingCount} ingredients`, `${stepCount} steps`];
  if (recipe.totalTime) metaParts.push(recipe.totalTime);
  else if (recipe.cookTime) metaParts.push(recipe.cookTime);
  if (recipe.yield) metaParts.push(recipe.yield);

  if (recipeBanner) {
    recipeBannerTitle.textContent = recipe.title || "Recipe Detected";
    recipeBannerMeta.textContent = metaParts.join(" • ");
    recipeBanner.classList.remove("hidden");
  }

  if (searchRecipeBar) {
    searchRecipeTitle.textContent = recipe.title || "Recipe on this page";
    searchRecipeBar.classList.remove("hidden");
  }

  // Auto-add "recipe" tag in stash view if not already present
  const existingTags = tagsInput.value
    .split(",")
    .map((t) => t.trim())
    .filter(Boolean);
  if (!existingTags.some((t) => t.toLowerCase() === "recipe")) {
    existingTags.push("recipe");
    tagsInput.value = existingTags.join(", ");
    autoAddedRecipeTag = true;
  }

  if (attachRecipeCb && !attachRecipeCb._listenerAttached) {
    attachRecipeCb._listenerAttached = true;
    attachRecipeCb.addEventListener("change", () => {
      const currentTags = tagsInput.value
        .split(",")
        .map((t) => t.trim())
        .filter(Boolean);
      if (!attachRecipeCb.checked && autoAddedRecipeTag) {
        tagsInput.value = currentTags.filter((t) => t.toLowerCase() !== "recipe").join(", ");
      } else if (attachRecipeCb.checked && !currentTags.some((t) => t.toLowerCase() === "recipe")) {
        currentTags.push("recipe");
        tagsInput.value = currentTags.join(", ");
      }
    });
  }

  if (bannerRecipeCardBtn) {
    bannerRecipeCardBtn.onclick = () => openInlineRecipeModal(recipe, existingItem);
  }
  if (bannerStartCookingBtn) {
    bannerStartCookingBtn.onclick = () => openFullRecipeTab(recipe, "cook", existingItem);
  }
  if (searchBarCardBtn) {
    searchBarCardBtn.onclick = () => openInlineRecipeModal(recipe, existingItem);
  }
  if (searchBarCookBtn) {
    searchBarCookBtn.onclick = () => openFullRecipeTab(recipe, "cook", existingItem);
  }
}

function closeInlineRecipeModal() {
  if (!recipeModal) return;
  recipeModal.classList.add("hidden");
  document.body.classList.remove("recipe-modal-open");
  stashView.classList.toggle("hidden", previousTabBeforeModal !== "stash");
  searchView.classList.toggle("hidden", previousTabBeforeModal !== "search");
}

if (recipeModalCloseBtn) {
  recipeModalCloseBtn.addEventListener("click", () => {
    closeInlineRecipeModal();
  });
}

if (recipeModalCookBtn) {
  recipeModalCookBtn.addEventListener("click", () => {
    if (activeModalRecipe) {
      openFullRecipeTab(activeModalRecipe, "cook", activeModalItem);
    }
  });
}

if (recipeModalPopoutBtn) {
  recipeModalPopoutBtn.addEventListener("click", () => {
    if (activeModalRecipe) {
      openFullRecipeTab(activeModalRecipe, "card", activeModalItem);
    }
  });
}

function openInlineRecipeModal(recipe, item) {
  if (!recipe || !recipeModal || !recipeModalBody) return;
  recipe = normalizeRecipeObject(recipe);
  if (!recipe.sourceUrl && currentTab && currentTab.url) {
    recipe.sourceUrl = currentTab.url;
  }
  activeModalRecipe = recipe;
  activeModalItem = item || null;

  if (recipeModal.classList.contains("hidden")) {
    previousTabBeforeModal = !stashView.classList.contains("hidden") ? "stash" : "search";
  }

  let html = `<div class="modal-recipe-title">${escapeHtml(recipe.title || "Recipe")}</div>`;
  if (recipe.description) {
    html += `<div class="modal-recipe-desc">${escapeHtml(recipe.description)}</div>`;
  }

  const chips = [];
  if (recipe.prepTime) chips.push(`<strong>Prep:</strong> ${escapeHtml(recipe.prepTime)}`);
  if (recipe.cookTime) chips.push(`<strong>Cook:</strong> ${escapeHtml(recipe.cookTime)}`);
  if (recipe.totalTime) chips.push(`<strong>Total:</strong> ${escapeHtml(recipe.totalTime)}`);
  if (recipe.yield) chips.push(`<strong>Yield:</strong> ${escapeHtml(recipe.yield)}`);
  if (recipe.cuisine) chips.push(escapeHtml(recipe.cuisine));
  if (recipe.category) chips.push(escapeHtml(recipe.category));
  if (chips.length > 0) {
    html += `<div class="modal-meta-strip">${chips.map((c) => `<span class="modal-meta-item">${c}</span>`).join("")}</div>`;
  }

  const ingredients = recipe.ingredients || [];
  if (ingredients.length > 0) {
    html += `<div class="modal-sec-title">Ingredients (${ingredients.length})</div>`;
    let currentSection = null;
    ingredients.forEach((ing) => {
      if (ing.section && ing.section !== currentSection) {
        currentSection = ing.section;
        html += `<div style="font-size:11px;font-weight:700;color:#ff9500;margin:6px 0 2px;">${escapeHtml(currentSection)}</div>`;
      }
      html += `<label class="modal-ing-row"><input type="checkbox"><span>${escapeHtml(ing.text)}</span></label>`;
    });
  }

  const instructions = recipe.instructions || [];
  if (instructions.length > 0) {
    html += `<div class="modal-sec-title">Instructions (${instructions.length})</div>`;
    let currentSection = null;
    instructions.forEach((step, idx) => {
      if (step.section && step.section !== currentSection) {
        currentSection = step.section;
        html += `<div style="font-size:11px;font-weight:700;color:#ff9500;margin:6px 0 4px;">${escapeHtml(currentSection)}</div>`;
      }
      const num = step.stepNumber || idx + 1;
      html += `<div class="modal-step-row"><span class="modal-step-num">${num}</span><div class="modal-step-text">${escapeHtml(step.text)}</div></div>`;
    });
  }

  recipeModalBody.innerHTML = html;
  recipeModalBody.querySelectorAll(".modal-ing-row input").forEach((cb) => {
    cb.addEventListener("change", () => {
      cb.closest(".modal-ing-row").classList.toggle("checked", cb.checked);
    });
  });

  stashView.classList.add("hidden");
  searchView.classList.add("hidden");
  document.body.classList.add("recipe-modal-open");
  recipeModal.classList.remove("hidden");
}

async function openFullRecipeTab(recipe, mode = "card", item = null) {
  if (!recipe) return;
  const normalized = normalizeRecipeObject(recipe);
  if (normalized && !normalized.sourceUrl) {
    normalized.sourceUrl = (item && item.url) || (currentTab && currentTab.url) || null;
  }
  try {
    await chrome.storage.local.set({
      stashActiveRecipe: normalized,
      stashActiveRecipeItemId: item && item.id ? item.id : null,
      stashActiveRecipeMode: mode,
    });
  } catch {}
  const url = chrome.runtime.getURL(`recipe.html?mode=${encodeURIComponent(mode)}`);
  chrome.tabs.create({ url });
  window.close();
}

// Self-contained function serialized and executed inside the target page via chrome.scripting.executeScript.
// Must not reference any outer closure variables.
function extractRecipeFromPageDOM() {
  function decodeEntities(str) {
    if (!str || typeof str !== "string") return "";
    const txt = document.createElement("textarea");
    txt.innerHTML = str.replace(/<[^>]+>/g, " ");
    return txt.value.replace(/\s+/g, " ").trim();
  }

  function formatISODuration(raw) {
    if (!raw || typeof raw !== "string") return null;
    const trimmed = raw.trim();
    if (!trimmed) return null;
    const upper = trimmed.toUpperCase();
    // Guard against negative durations (e.g., "-PT15M" or "PT-15M")
    if (upper.startsWith("-P")) return null;
    if (upper.startsWith("P") && upper.includes("-")) return null;
    if (!upper.startsWith("P")) return trimmed;

    const m = upper.match(
      /^P(?:(\d+)\s*D)?(?:T(?:(\d+)\s*H)?(?:(\d+)\s*M)?(?:(\d+)\s*S)?)?$/
    );
    if (!m) return null;

    const days = m[1] ? parseInt(m[1], 10) || 0 : 0;
    const hours = (m[2] ? parseInt(m[2], 10) || 0 : 0) + days * 24;
    const minutes = m[3] ? parseInt(m[3], 10) || 0 : 0;
    const seconds = m[4] ? parseInt(m[4], 10) || 0 : 0;

    if (hours > 200) return null;

    const parts = [];
    if (hours > 0) parts.push(`${hours} hr`);
    if (minutes > 0) parts.push(`${minutes} min`);
    else if (hours === 0 && seconds > 0) parts.push(`${seconds} sec`);
    return parts.length > 0 ? parts.join(" ") : null;
  }

  function extractText(val) {
    if (!val) return null;
    if (typeof val === "string") {
      const cleaned = decodeEntities(val);
      return cleaned || null;
    }
    if (typeof val === "number") return String(val);
    if (Array.isArray(val)) {
      for (const item of val) {
        const s = extractText(item);
        if (s) return s;
      }
      return null;
    }
    if (typeof val === "object") {
      return extractText(val.name || val.text || val["@value"] || val.title);
    }
    return null;
  }

  function extractStringList(val) {
    if (!val) return null;
    if (typeof val === "string") return decodeEntities(val) || null;
    if (Array.isArray(val)) {
      const list = val.map((item) => extractText(item)).filter(Boolean);
      return list.length > 0 ? list.join(", ") : null;
    }
    return extractText(val);
  }

  function extractYield(val) {
    if (!val) return null;
    if (typeof val === "number") return `${val} servings`;
    if (typeof val === "string") return decodeEntities(val) || null;
    if (Array.isArray(val)) {
      const strings = val.map((item) => extractText(item)).filter(Boolean);
      const descriptive = strings.find((s) => /[a-zA-Z]/.test(s));
      return descriptive || strings[0] || null;
    }
    return extractText(val);
  }

  function extractAuthor(val) {
    if (!val) return null;
    if (typeof val === "string") return decodeEntities(val) || null;
    if (Array.isArray(val)) {
      const names = val.map(extractAuthor).filter(Boolean);
      return names.length > 0 ? names.join(", ") : null;
    }
    if (typeof val === "object") {
      return extractText(val.name || val.author);
    }
    return null;
  }

  function extractImageURL(val) {
    if (!val) return null;
    if (typeof val === "string") return val.trim() || null;
    if (Array.isArray(val)) {
      const urls = val.map((item) => extractImageURL(item)).filter(Boolean);
      if (urls.length === 0) return null;
      const thumbRe = /-\d+x\d+\.[a-zA-Z]+$/;
      const fullRes = urls.filter((u) => !thumbRe.test(u));
      return fullRes.length > 0 ? fullRes[fullRes.length - 1] : urls[urls.length - 1];
    }
    if (typeof val === "object") {
      return extractImageURL(val.url || val.contentUrl || val["@id"]);
    }
    return null;
  }

  function isSectionHeaderLine(line) {
    const trimmed = (line || "").trim();
    if (!trimmed || trimmed.length > 65) return false;
    if (trimmed.endsWith(":")) return true;
    const lower = trimmed.toLowerCase();
    return (
      (lower.startsWith("for the ") || lower.startsWith("for ")) &&
      !/\d/.test(trimmed)
    );
  }

  function cleanSectionHeader(line) {
    return (line || "")
      .trim()
      .replace(/^#+/, "")
      .replace(/:$/, "")
      .replace(/^\*+|\*+$/g, "")
      .trim();
  }

  function parseIngredientList(raw) {
    const arr = Array.isArray(raw) ? raw : raw ? [raw] : [];
    const results = [];
    let currentSection = null;
    for (const item of arr) {
      const text = extractText(item);
      if (!text) continue;
      if (isSectionHeaderLine(text)) {
        currentSection = cleanSectionHeader(text);
      } else {
        results.push({ text, section: currentSection });
      }
    }
    return results;
  }

  function cleanStepPrefix(line) {
    return (line || "")
      .replace(/^(?:step\s*\d+[\s:.\-]*|\d+[\s.\)\-]+)\s*/i, "")
      .trim();
  }

  function splitNumberedSteps(text) {
    if (!text || typeof text !== "string") return [];
    const lines = text
      .split(/\r?\n+/)
      .map((l) => cleanStepPrefix(decodeEntities(l)))
      .filter(Boolean);
    return lines.length > 0 ? lines : [cleanStepPrefix(decodeEntities(text))].filter(Boolean);
  }

  function parseInstructions(raw) {
    const results = [];
    let stepNum = 1;

    function appendStep(text, title, section) {
      const cleaned = cleanStepPrefix(decodeEntities(text));
      if (!cleaned) return;
      const cleanTitle = title ? decodeEntities(title).trim() : null;
      const isGenericStepTitle = cleanTitle
        ? /^(?:step\s*#?\s*\d+|\d+)[\s:.\-)*]*$/i.test(cleanTitle)
        : false;
      const finalTitle =
        cleanTitle &&
        !isGenericStepTitle &&
        !cleaned.toLowerCase().startsWith(cleanTitle.toLowerCase())
          ? cleanTitle
          : null;
      results.push({
        stepNumber: stepNum++,
        title: finalTitle || null,
        text: cleaned,
        section: section || null,
      });
    }

    function walk(node, section) {
      if (!node) return;
      if (typeof node === "string") {
        splitNumberedSteps(node).forEach((s) => appendStep(s, null, section));
        return;
      }
      if (Array.isArray(node)) {
        node.forEach((n) => walk(n, section));
        return;
      }
      if (typeof node === "object") {
        const typeStr = extractText(node["@type"]) || "";
        if (typeStr.toLowerCase().includes("howtosection")) {
          const secName = extractText(node.name) || section;
          walk(node.itemListElement || node.steps || node.text, secName);
          return;
        }
        if (node.itemListElement) {
          walk(node.itemListElement, extractText(node.name) || section);
          return;
        }
        const text = extractText(node.text || node.description || node.name);
        const name = extractText(node.name);
        if (text) {
          appendStep(text, name !== text ? name : null, section);
        }
      }
    }

    walk(raw, null);
    return results;
  }

  function parseNutrition(raw) {
    if (!raw || typeof raw !== "object") return null;
    const mapping = [
      ["calories", "Calories"],
      ["carbohydrateContent", "Carbs"],
      ["proteinContent", "Protein"],
      ["fatContent", "Fat"],
      ["saturatedFatContent", "Saturated Fat"],
      ["fiberContent", "Fiber"],
      ["sugarContent", "Sugar"],
      ["sodiumContent", "Sodium"],
      ["servingSize", "Serving Size"],
    ];
    const out = {};
    for (const [k, label] of mapping) {
      const v = extractText(raw[k]);
      if (v) out[label] = v;
    }
    return Object.keys(out).length > 0 ? out : null;
  }

  function isRecipeType(typeVal) {
    if (!typeVal) return false;
    if (typeof typeVal === "string") {
      const lower = typeVal.toLowerCase();
      return (
        lower === "recipe" ||
        lower.endsWith("/recipe") ||
        lower.endsWith(":recipe") ||
        lower.endsWith("#recipe")
      );
    }
    if (Array.isArray(typeVal)) {
      return typeVal.some(isRecipeType);
    }
    return false;
  }

  function findRecipeObjects(node, out) {
    if (!node) return;
    if (Array.isArray(node)) {
      node.forEach((item) => findRecipeObjects(item, out));
      return;
    }
    if (typeof node === "object") {
      if (isRecipeType(node["@type"])) {
        out.push(node);
      }
      if (Array.isArray(node["@graph"])) {
        findRecipeObjects(node["@graph"], out);
      }
      for (const [k, v] of Object.entries(node)) {
        if (k !== "@graph" && v && typeof v === "object") {
          findRecipeObjects(v, out);
        }
      }
    }
  }

  // Tier 1: JSON-LD
  const scripts = document.querySelectorAll('script[type*="ld+json"]');
  const candidates = [];
  scripts.forEach((s) => {
    const raw = (s.textContent || "").trim();
    if (!raw) return;
    try {
      const parsed = JSON.parse(raw);
      findRecipeObjects(parsed, candidates);
    } catch {
      // Try cleaning control chars
      try {
        const cleaned = raw.replace(/[\u0000-\u001F]+/g, " ");
        findRecipeObjects(JSON.parse(cleaned), candidates);
      } catch {}
    }
  });

  const cleanDOMSectionHeading = (raw) => {
    const cleaned = cleanSectionHeader(decodeEntities(raw || ""));
    if (!cleaned || cleaned.length > 65) return null;
    const lower = cleaned.toLowerCase();
    if (lower === "ingredients" || lower === "ingredient" || lower === "shopping list") {
      return null;
    }
    return cleaned;
  };

  const extractDOMIngredientGroups = () => {
    // Strategy A: WP Recipe Maker explicit groups
    const wprmContainer = document.querySelector(".wprm-recipe-ingredients-container");
    const wprmScope = wprmContainer || document;
    const wprmGroups = wprmScope.querySelectorAll(".wprm-recipe-ingredient-group");
    if (wprmGroups.length > 0) {
      const grouped = [];
      wprmGroups.forEach((group) => {
        const groupNameEl = group.querySelector(".wprm-recipe-group-name");
        const section = groupNameEl ? cleanDOMSectionHeading(groupNameEl.textContent) : null;
        group.querySelectorAll(".wprm-recipe-ingredient").forEach((el) => {
          const text = decodeEntities(el.textContent);
          if (text) grouped.push({ text, section });
        });
      });
      if (grouped.length > 0) return grouped;
    }

    // Strategy B: Tasty Recipes, Mediavine Create, and generic ingredient containers
    const containerSelectors = [
      ".tasty-recipes-ingredients-body",
      ".tasty-recipes-ingredients",
      ".tasty-recipe-ingredients",
      ".mv-create-ingredients",
      ".ersIngredients",
      ".recipe-ingredients",
    ];
    for (const sel of containerSelectors) {
      const container = document.querySelector(sel);
      if (!container) continue;
      const items = [];
      let currentSection = null;
      const nodes = container.querySelectorAll("h2, h3, h4, h5, h6, p > strong, p > b, li");
      nodes.forEach((node) => {
        const tag = node.tagName.toLowerCase();
        if (tag === "li") {
          const text = decodeEntities(node.textContent);
          if (text) items.push({ text, section: currentSection });
        } else if (tag === "strong" || tag === "b") {
          const parentText = decodeEntities(node.parentElement ? node.parentElement.textContent : "");
          const ownText = decodeEntities(node.textContent);
          if (parentText && ownText && parentText === ownText) {
            const heading = cleanDOMSectionHeading(ownText);
            if (heading) currentSection = heading;
          }
        } else {
          const heading = cleanDOMSectionHeading(node.textContent);
          if (heading) currentSection = heading;
        }
      });
      if (items.some((i) => i.section)) return items;
    }

    return [];
  };

  const normalizedMatchWords = (text) => {
    const words = new Set();
    const parts = String(text || "").toLowerCase().match(/[a-z0-9]{2,}/g) || [];
    parts.forEach((w) => words.add(w));
    return words;
  };

  const wordOverlapScore = (a, b) => {
    if (!a.size || !b.size) return 0;
    let inter = 0;
    a.forEach((w) => {
      if (b.has(w)) inter++;
    });
    if (inter === 0) return 0;
    return inter / Math.min(a.size, b.size);
  };

  const enrichIngredientsWithDOMSections = (ingredients) => {
    if (!Array.isArray(ingredients) || ingredients.length === 0) return ingredients;
    if (ingredients.some((i) => i.section && String(i.section).trim())) return ingredients;

    const domItems = extractDOMIngredientGroups();
    if (!domItems.some((i) => i.section)) return ingredients;

    const ingWords = ingredients.map((i) => normalizedMatchWords(i.text));
    const domWords = domItems.map((i) => normalizedMatchWords(i.text));

    if (ingredients.length === domItems.length) {
      let matches = 0;
      for (let i = 0; i < ingredients.length; i++) {
        if (wordOverlapScore(ingWords[i], domWords[i]) >= 0.4) matches++;
      }
      if (matches / ingredients.length >= 0.6) {
        return ingredients.map((ing, i) => ({
          text: ing.text,
          section: domItems[i].section || null,
        }));
      }
    }

    const assigned = new Array(ingredients.length).fill(null);
    let matchedCount = 0;
    let domCursor = 0;
    for (let i = 0; i < ingredients.length; i++) {
      const windowEnd = Math.min(domItems.length, domCursor + 5);
      let bestIdx = -1;
      let bestScore = 0;
      for (let j = domCursor; j < windowEnd; j++) {
        const score = wordOverlapScore(ingWords[i], domWords[j]);
        if (score > bestScore) {
          bestScore = score;
          bestIdx = j;
        }
      }
      if (bestIdx >= 0 && bestScore >= 0.4) {
        assigned[i] = domItems[bestIdx].section || null;
        matchedCount++;
        domCursor = bestIdx + 1;
      }
    }

    if (matchedCount / ingredients.length < 0.5) return ingredients;

    for (let i = 1; i < assigned.length - 1; i++) {
      if (!assigned[i] && assigned[i - 1] && assigned[i - 1] === assigned[i + 1]) {
        assigned[i] = assigned[i - 1];
      }
    }

    return ingredients.map((ing, i) => ({ text: ing.text, section: assigned[i] }));
  };

  for (const obj of candidates) {
    const title = extractText(obj.name || obj.headline) || document.title || "Recipe";
    const ingredients = enrichIngredientsWithDOMSections(
      parseIngredientList(obj.recipeIngredient || obj.ingredients)
    );
    const instructions = parseInstructions(obj.recipeInstructions);

    if (ingredients.length > 0 || instructions.length > 0) {
      return {
        title,
        description: extractText(obj.description),
        imageUrl: extractImageURL(obj.image || obj.thumbnailUrl),
        author: extractAuthor(obj.author || obj.creator),
        sourceUrl: window.location.href,
        yield: extractYield(obj.recipeYield || obj.yield),
        prepTime: formatISODuration(extractText(obj.prepTime)),
        cookTime: formatISODuration(extractText(obj.cookTime)),
        totalTime: formatISODuration(extractText(obj.totalTime)),
        category: extractStringList(obj.recipeCategory),
        cuisine: extractStringList(obj.recipeCuisine),
        ingredients,
        instructions,
        nutrition: parseNutrition(obj.nutrition),
      };
    }
  }

  // Tier 2: Microdata
  const microRoot = document.querySelector('[itemtype*="schema.org/Recipe" i]');
  if (microRoot) {
    const getProp = (prop) => {
      const el = microRoot.querySelector(`[itemprop="${prop}"]`);
      if (!el) return null;
      return (
        el.getAttribute("content") ||
        el.getAttribute("datetime") ||
        decodeEntities(el.textContent)
      );
    };
    const ingEls = microRoot.querySelectorAll(
      '[itemprop="recipeIngredient"], [itemprop="ingredients"]'
    );
    const ingredients = enrichIngredientsWithDOMSections(
      Array.from(ingEls)
        .map((el) => decodeEntities(el.textContent))
        .filter(Boolean)
        .map((text) => ({ text, section: null }))
    );

    const instEls = microRoot.querySelectorAll('[itemprop="recipeInstructions"]');
    const instructions = [];
    let stepNum = 1;
    instEls.forEach((el) => {
      const stepItems = el.querySelectorAll("li, p, [itemprop='step'], [itemprop='text']");
      if (stepItems.length > 0) {
        stepItems.forEach((li) => {
          const t = cleanStepPrefix(decodeEntities(li.textContent));
          if (t) instructions.push({ stepNumber: stepNum++, title: null, text: t, section: null });
        });
      } else {
        splitNumberedSteps(el.textContent).forEach((t) => {
          instructions.push({ stepNumber: stepNum++, title: null, text: t, section: null });
        });
      }
    });

    if (ingredients.length >= 2 && instructions.length >= 1) {
      return {
        title: getProp("name") || document.title || "Recipe",
        description: getProp("description"),
        imageUrl: null,
        author: getProp("author"),
        sourceUrl: window.location.href,
        yield: getProp("recipeYield"),
        prepTime: formatISODuration(getProp("prepTime")),
        cookTime: formatISODuration(getProp("cookTime")),
        totalTime: formatISODuration(getProp("totalTime")),
        category: getProp("recipeCategory"),
        cuisine: getProp("recipeCuisine"),
        ingredients,
        instructions,
        nutrition: null,
      };
    }
  }

  // Tier 3: Common Recipe Plugin DOM Classes (WP Recipe Maker, Tasty, Create, Mediavine)
  const ingSelectors = [
    ".wprm-recipe-ingredient",
    ".tasty-recipes-ingredients li",
    ".tasty-recipe-ingredients li",
    ".mv-create-ingredients li",
    ".ersIngredients li",
    ".recipe-ingredients li",
    '[class*="recipe-ingredient"] li',
  ];
  const stepSelectors = [
    ".wprm-recipe-instruction-text",
    ".wprm-recipe-instruction",
    ".tasty-recipes-instructions li",
    ".tasty-recipe-instructions li",
    ".mv-create-instructions li",
    ".ersInstructions li",
    ".recipe-instructions li",
    '[class*="recipe-instruction"] li',
  ];

  let domIngs = extractDOMIngredientGroups();
  if (domIngs.length < 2) {
    for (const sel of ingSelectors) {
      const els = document.querySelectorAll(sel);
      if (els.length >= 2) {
        domIngs = Array.from(els)
          .map((el) => decodeEntities(el.textContent))
          .filter(Boolean)
          .map((text) => ({ text, section: null }));
        if (domIngs.length >= 2) break;
      }
    }
  }

  let domSteps = [];
  for (const sel of stepSelectors) {
    const els = document.querySelectorAll(sel);
    if (els.length >= 1) {
      let stepNum = 1;
      domSteps = Array.from(els)
        .map((el) => cleanStepPrefix(decodeEntities(el.textContent)))
        .filter(Boolean)
        .map((text) => ({ stepNumber: stepNum++, title: null, text, section: null }));
      if (domSteps.length >= 1) break;
    }
  }

  if (domIngs.length >= 2 && domSteps.length >= 1) {
    const titleEl = document.querySelector(
      ".wprm-recipe-name, .tasty-recipes-title, .mv-create-title, h1"
    );
    const summaryEl = document.querySelector(
      ".wprm-recipe-summary, .tasty-recipes-description"
    );
    return {
      title: (titleEl && decodeEntities(titleEl.textContent)) || document.title || "Recipe",
      description: (summaryEl && decodeEntities(summaryEl.textContent)) || null,
      imageUrl: null,
      author: null,
      sourceUrl: window.location.href,
      yield: null,
      prepTime: null,
      cookTime: null,
      totalTime: null,
      category: null,
      cuisine: null,
      ingredients: domIngs,
      instructions: domSteps,
      nutrition: null,
    };
  }

  return null;
}

init();


