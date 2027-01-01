test("user reuses the intro across episodes but not across seasons or folders", async ctx => {
  // Given episodes with several naming conventions.
  await ctx.activate("onPlayerOpen");
  // When grouping the episode for persistence.
  const scope = (url, seriesId="", title="") => ctx.eval(
    'require("./rules.js").scope(' + JSON.stringify({url, seriesId, title}) + ',true).key'
  );
  // Then unrelated files and source folders do not inherit a skip.
  expect(scope("/TV/01.mkv")).toBe(scope("/TV/02.mkv"));
  expect(scope("/TV/Show.S01E02.mkv")).toBe(scope("/TV/Show.S01E03.mkv"));
  expect(scope("/TV/Show.S01E02.mkv") === scope("/TV/Show.S02E01.mkv")).toBe(false);
  expect(scope("/TV/Show.S01E02.mkv") === scope("/TV/Alt.S01E02.mkv")).toBe(false);
  expect(scope("/TV/Show.S01E02.mkv") === scope("/Alt/Show.S01E01.mkv")).toBe(false);
  expect(scope("/TV/剧名 第02集.mkv")).toBe(scope("/TV/剧名 第03集.mkv"));
  expect(scope("/TV/Story - 02 [1080p].mkv")).toBe(scope("/TV/Story - 03 [1080p].mkv"));
  expect(scope("/films/Film 2020.mp4") === scope("/films/Film 2021.mp4")).toBe(false);
  expect(scope("https://host/234?key=secret","series","S01E02")).toBe(scope("https://host/6","series","S01E03"));
  expect(scope("a","series","S1 第2話")).toBe(scope("b","series","시즌 1 5화"));
  expect(scope("a","series","S1 第2話") === scope("b","series","시즌 2 1화")).toBe(false);
  expect(scope("https://host/234?key=secret","series","S01E02").includes("secret")).toBe(false);
});

test("user preserves the post-credits scene when the next episode is shorter", async ctx => {
  // Given a 100-second episode with a ten-second cold open and five seconds after the credits.
  await ctx.activate("onPlayerOpen");
  // When applying the same offsets to a 90-second episode.
  const results = ctx.eval('require("./rules.js").segments(90,{introStart:10,introEnd:30,outroStart:20,outroEnd:5},[])');
  // Then the title sequence remains fixed and the outro is relative to the end.
  expect(results).toEqual([{kind:"intro", start:10, end:30}, {kind:"outro", start:70, end:85}]);
});

test("user gets a skip prompt for multilingual title chapters without skipping generic story chapters", async ctx => {
  // Given a mix of alternate and misleading chapter names.
  await ctx.activate("onPlayerOpen");
  // When no user rules exist.
  const chapters = [{title:"The Opening Act",time:0},{title:"片头曲",time:30},{title:"Part 1",time:120},
                    {title:"エンディング",time:900},{title:"Next",time:990}];
  const result=ctx.eval('require("./rules.js").segments(1000,{},'+JSON.stringify(chapters)+')');
  // Then opening and closing credits stop at the next chapter.
  expect(result).toEqual([{kind:"intro",start:30,end:120},{kind:"outro",start:900,end:990}]);
});

test("user does not skip implausibly long or reversed sections in a short special", async ctx => {
  // Given a special shorter than the usual intro.
  await ctx.activate("onPlayerOpen");
  // When the intro exceeds half its running time and the outro boundaries are reversed.
  const result=ctx.eval('require("./rules.js").segments(100,{introEnd:90,outroStart:5,outroEnd:20},[])');
  // Then neither section should skip.
  expect(result).toEqual([]);
});
