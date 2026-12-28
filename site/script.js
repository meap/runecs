const COPIED_FEEDBACK_MS = 1500;
const TAB_STEP_BY_KEY = { ArrowRight: 1, ArrowLeft: -1 };

const tabs = document.querySelectorAll('[role="tab"]');
const copyButtons = document.querySelectorAll(".copy");
const copyStatus = document.getElementById("copy-status");
let copiedFeedbackTimer;

function siblingTabs(tab) {
  return [...tab.closest('[role="tablist"]').querySelectorAll('[role="tab"]')];
}

function selectTab(selectedTab) {
  resetCopyFeedback();
  for (const tab of siblingTabs(selectedTab)) {
    const isSelected = tab === selectedTab;
    tab.setAttribute("aria-selected", String(isSelected));
    tab.tabIndex = isSelected ? 0 : -1;
    document.getElementById(tab.getAttribute("aria-controls")).hidden = !isSelected;
  }
}

function moveTabFocus(event) {
  const step = TAB_STEP_BY_KEY[event.key];
  if (!step) return;

  event.preventDefault();
  const siblings = siblingTabs(event.currentTarget);
  const nextIndex = (siblings.indexOf(event.currentTarget) + step + siblings.length) % siblings.length;
  siblings[nextIndex].focus();
  selectTab(siblings[nextIndex]);
}

function isMacOS() {
  return navigator.userAgent.includes("Macintosh");
}

async function copyCommand(button) {
  const command = document.getElementById(button.dataset.copyFrom);
  resetCopyFeedback();

  try {
    await navigator.clipboard.writeText(command.textContent);
  } catch {
    askForManualCopy(command);
    return;
  }

  showCopied(button);
}

function showCopied(button) {
  button.classList.add("is-copied");
  copyStatus.textContent = "Copied to clipboard";
  copiedFeedbackTimer = setTimeout(resetCopyFeedback, COPIED_FEEDBACK_MS);
}

function askForManualCopy(command) {
  getSelection().selectAllChildren(command);
  copyStatus.textContent = "Copy failed. The command is selected, copy it manually.";
  copyStatus.className = "copy-failure";
}

function resetCopyFeedback() {
  clearTimeout(copiedFeedbackTimer);
  copyStatus.textContent = "";
  copyStatus.className = "visually-hidden";
  for (const button of copyButtons) {
    button.classList.remove("is-copied");
  }
}

for (const tab of tabs) {
  tab.addEventListener("click", () => selectTab(tab));
  tab.addEventListener("keydown", moveTabFocus);
}

for (const button of copyButtons) {
  button.addEventListener("click", () => copyCommand(button));
}

if (!isMacOS()) {
  selectTab(document.getElementById("tab-curl"));
}
