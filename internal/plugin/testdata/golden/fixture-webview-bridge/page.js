const bp = window.beeplayer;
bp.state.subscribe("bridge.visits", n => document.querySelector("output").value = n);
bp.surface.setAutoHeight(120);
bp.surface.setHitRegions([{x:0, y:0, width:100, height:32}]);
bp.theme.onChange(() => console.info("theme changed"));
bp.invoke("visit", {}).catch(console.error);
