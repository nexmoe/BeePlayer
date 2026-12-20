applyI18n();

const form = document.querySelector("form");
const status = document.querySelector("[role=status]");
const save = form.querySelector("button");

getOptions().then((options) => {
  for (const key of Object.keys(defaults)) {
    const input = form.elements.namedItem(key);
    if (input.type === "checkbox") {
      input.checked = options[key] === true;
    } else {
      input.value = options[key] === "iina" ? "iina" : "beeplayer";
    }
  }
  save.disabled = false;
}).catch((error) => { status.textContent = error.message; });

form.addEventListener("input", () => { status.textContent = ""; });
form.addEventListener("submit", async (event) => {
  event.preventDefault();
  save.disabled = true;
  try {
    const values = new FormData(form);
    const options = { scheme: values.get("scheme") };
    for (const key of ["show_popup", ...playbackOptions]) {
      options[key] = values.has(key);
    }
    await preferences.set(options);
    status.textContent = msg("statusSettingsSaved", "Settings saved.");
  } catch (error) {
    status.textContent = error.message;
  } finally {
    save.disabled = false;
  }
});
