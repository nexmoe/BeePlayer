// The global instance owns one remote session across all player windows.
if (!beeplayer.global.getLabel()) {
  const {column, row, text, button, iconButton, list} = require("beeplayer/ui");
  const t = key => beeplayer.i18n.t(key);
  const systemAirPlay = beeplayer.app.getPlatform() === "darwin";

  beeplayer.ui.registerSurface("cast", surface => {
    let state = {}, busy = "", searched = false, timer = null, revision = 0;
    const label = (key, tone = "secondary") => text(t(key), {tone, size: 12});
    const deviceLabel = name => name.replace(/ \(\d{1,3}(?:\.\d{1,3}){3}\)$/, "");

    function draw() {
      const items = [];
      if (state.selected) {
        items.push(label(state.state === "connecting" ? "starting" : "connected"),
          text(deviceLabel(state.selected), {weight: "semibold"}),
          button(t(state.state === "connecting" ? "cancel" : "stop"), {onClick: "stop", disabled: !!busy}));
      } else {
        items.push(row({justify: "between"}, [
          text(t("nearby"), {weight: "semibold"}),
          iconButton(t("discover"), {icon: "refresh", tooltip: t("discover"), onClick: "discover", disabled: !!busy}),
        ]));
        if (busy === "discover") {
          items.push(label("searching"));
        } else if (busy === "start" || busy === "airplay") {
          items.push(label("starting"));
        } else {
          // Keep receiver indices from the host. macOS lists AirPlay receivers in its system picker.
          const devices = (state.devices || [])
            .map((name, index) => ({label: deviceLabel(name), value: String(index)}))
            .filter(device => !systemAirPlay || !device.label.endsWith(" · AirPlay"));
          const noLANDevices = devices.length === 0;
          if (systemAirPlay) devices.unshift({label: t("airPlay"), value: "airplay"});
          if (devices.length) items.push(list({gap: 2, maxHeight: 168, items: devices, onSelect: "selectDevice"}));
          if (searched && noLANDevices && (!state.error || state.error === "empty")) {
            items.push(label(systemAirPlay ? "emptyLAN" : "empty"));
          }
        }
      }
      if (state.error && state.error !== "empty") items.push(label(state.error, "warning"));
      surface.render(column({gap: 6}, items));
    }

    async function send(action, value = 0, playerLabel = "") {
      if (busy) return;
      if (timer !== null) clearTimeout(timer);
      const rev = ++revision;
      try {
        // Consume the native gesture before crossing any async boundary.
        const pending = beeplayer.player.cast(action, value, playerLabel);
        if (action !== "status") {
          busy = action;
          if (action === "discover") searched = true;
          state.error = "";
          draw();
        }
        const result = await pending;
        if (rev !== revision) return;
        state = result || {error: "unavailable"};
      } catch (_) {
        if (rev !== revision) return;
        state.error = "unavailable";
      }
      busy = "";
      draw();
      if (state.selected) timer = setTimeout(() => send("status"), state.state === "connecting" ? 500 : 2500);
    }

    surface.onAction(({action, payload, playerLabel}) => {
      if (action === "cast") return send(searched || state.selected ? "status" : "discover");
      if (action === "selectDevice") {
        if (payload?.value === "airplay" && systemAirPlay) return send("airplay", 0, playerLabel);
        if (/^\d+$/.test(payload?.value || "")) return send("start", Number(payload.value), playerLabel);
      }
      if (action === "discover" || action === "stop") return send(action);
    });
    beeplayer.app.onLocaleChanged(draw);
    draw();
    return () => {
      revision++;
      if (timer !== null) clearTimeout(timer);
    };
  });
}
