applyI18n();

const form = document.querySelector("form");
const status = document.querySelector("[role=status]");
let source;
let options;

Promise.all([extension.tabs.query({ active: true, currentWindow: true }), getOptions()])
  .then(([[tab], saved]) => {
    options = saved;
    source = tab?.url;
    playerURL(source, options);
    for (const key of playbackOptions) {
      form.elements.namedItem(key).checked = options[key] === true;
    }
    form.querySelector("button").disabled = false;
  }).catch((error) => { status.textContent = error.message; });

form.addEventListener("submit", (event) => {
  event.preventDefault();
  const values = new FormData(form);
  const selected = { ...options };
  for (const key of playbackOptions) selected[key] = values.has(key);
  clickPlayerLink(playerURL(source, selected));
});

document.querySelector("#settings").addEventListener("click", () => extension.runtime.openOptionsPage());
