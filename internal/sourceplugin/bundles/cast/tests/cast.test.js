test("user opens the localized Cast device chooser from playback controls", async ctx => {
  // Given a new installation
  ctx.app.setLocale("zh-Hans");
  // When opening the device chooser from playback controls
  await ctx.activate();
  // Then the chooser offers a refresh action alongside the device list
  expect(ctx.main.slot("main.osc.right").hasContribution("cast")).toBe(true);
  expect(ctx.main.slot("main.sidebar.tabs").hasContribution("cast")).toBe(false);
  const panel = ctx.renderSDUI("cast");
  expect(panel.text()).toContain("附近的设备");
  expect(panel.findAll(n => n.type === "iconButton").map(n => n.props.onClick)).toEqual(["discover"]);
  expect(panel.findAll(n => n.type === "button")).toEqual([]);
  await ctx.app.setLocale("en");
  expect(ctx.renderSDUI("cast").text()).toContain("Nearby devices");
});

test("the chooser offers one AirPlay entry on macOS and keeps LAN receiver indices", async ctx => {
  ctx.app.setLocale("en");
  await ctx.activate();
  const systemAirPlay = ctx.eval('beeplayer.app.getPlatform() === "darwin"');
  ctx.eval(`beeplayer.player.cast = async () => ({
    devices: ["TV · AirPlay (192.168.0.2)", "Speakers · DLNA (192.168.0.3)"]
  })`);

  const panel = ctx.renderSDUI("cast");
  panel.click("discover");
  expect(panel.findAll(n => n.type === "list").map(n => n.props.items)).toEqual([[
    systemAirPlay ? {label: "AirPlay…", value: "airplay"} : {label: "TV · AirPlay", value: "0"},
    {label: "Speakers · DLNA", value: "1"},
  ]]);
});
