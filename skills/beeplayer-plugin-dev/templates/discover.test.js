test("user refreshes Discover", async ctx => {
  await ctx.activate("onWelcomeOpen");
  expect(ctx.welcome.slot("welcome.sidebar.nav").hasContribution("discover")).toBe(true);
  const page = await ctx.renderSDUI("welcome.page:discover");
  await page.click("refresh");
  expect(page.text()).toContain("Discover 1");
});
