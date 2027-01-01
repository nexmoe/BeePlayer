test("user opens the sidebar for a multipart video without sharing its file path", async ctx => {
  // Given a local file named after a video and part.
  ctx.player.set("url", "/private/season/BV17x411w7KC.mp4");
  // When opening the player, then the sidebar offers just its public identifier.
  await ctx.activate("onPlayerOpen");
  expect(ctx.main.slot("main.sidebar.tabs").hasContribution("danmaku")).toBe(true);
  const panel = ctx.renderSDUI("danmaku");
  expect(panel.findAll({type:"input"})[0].props.value).toBe("BV17x411w7KC");
  expect(ctx.stage.comments()).toEqual([]);
  expect(ctx.logs.errors()).toEqual([]);
});

test("user keeps local titles private and can correct an empty search", async ctx => {
  // Given a title with no public video identifier.
  ctx.player.set("url", "/private/videos/recording.mp4");
  await ctx.activate("onPlayerOpen");
  const panel = ctx.renderSDUI("danmaku");
  // When searching before entering a query, then the sidebar asks for a source.
  await panel.click("find");
  expect(panel.text()).toContain("Enter a title");
  await ctx.app.setLocale("zh-Hans");
  expect(ctx.renderSDUI("danmaku").text()).toContain("查找弹幕");
  expect(ctx.logs.errors()).toEqual([]);
});

test("user imports XML with fixed, scrolling and invalid comments", async ctx => {
  // Given a local Bilibili export whose content includes unsupported scripted comments.
  await ctx.activate("onPlayerOpen");
  const xml = '<i><d p="12,4,25,255">A &lt; B</d><d p="1.25,1,25,65535">早&#x1f600;</d>' +
    '<d p="-4,1,25,0">negative</d><d p="2,7,22,0">script</d><d p="4,5,25,16777215">top</d></i>';
  // When reading the export, then only displayable comments remain, in playback order.
  const result = ctx.eval('require("./source.js").parseXML(' + JSON.stringify(xml) + ')');
  expect(result.map(row => [row.time,row.mode,row.color,row.text])).toEqual([
    [1.25,"scroll","#00ffff","早😀"],[4,"top","#ffffff","top"],[12,"bottom","#0000ff","A < B"]
  ]);
});
