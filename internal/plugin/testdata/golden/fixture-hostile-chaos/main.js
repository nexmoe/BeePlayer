// Destructive stress cases are explicitly invoked by the isolated test runner.
globalThis.attacks = {
  escape: () => require("../outside.js"),
  permission: () => beeplayer.library.query({}),
  protected: () => beeplayer.ui.modifySlot("settings.page.plugin", {kind:"hide"}),
  budget: () => beeplayer.ui.render("page", Array.from({length:10000}, () => ({type:"text"}))),
  spin: () => { while (true) {} },
  memory: () => { const blocks = []; while (true) blocks.push(new ArrayBuffer(1024*1024)); },
  flood: () => { for (let i=0;i<2000;i++) console.log("duplicate"); },
  secret: () => { beeplayer.secrets.set("token","never-print"); console.error("never-print"); }
};
globalThis.golden = "hostile";
