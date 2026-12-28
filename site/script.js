const COPIED_FEEDBACK_MS = 1500;
const TAB_STEP_BY_KEY = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 };

const tabs = [...document.querySelectorAll('[role="tab"]')];
const copyStatus = document.getElementById("copy-status");

function selectTab(selectedTab) {
  for (const tab of tabs) {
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
  const nextIndex = (tabs.indexOf(event.currentTarget) + step + tabs.length) % tabs.length;
  tabs[nextIndex].focus();
  selectTab(tabs[nextIndex]);
}

async function copyCommand(button) {
  const command = document.getElementById(button.dataset.copyFrom).textContent;
  await navigator.clipboard.writeText(command);

  button.classList.add("is-copied");
  copyStatus.textContent = "Copied to clipboard";
  setTimeout(() => {
    button.classList.remove("is-copied");
    copyStatus.textContent = "";
  }, COPIED_FEEDBACK_MS);
}

for (const tab of tabs) {
  tab.addEventListener("click", () => selectTab(tab));
  tab.addEventListener("keydown", moveTabFocus);
}

for (const button of document.querySelectorAll(".copy")) {
  button.addEventListener("click", () => copyCommand(button));
}
