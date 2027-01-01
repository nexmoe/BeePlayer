# Douban Watch History

Use BeePlayer's MCP server to read public Douban movie, book and music records, browse film and TV charts, search titles and look up movie details.

For personal records, open **Settings → Plugin Settings → Douban Watch History** and enter your Douban user ID or profile URL. Use **Open My Douban** to find your profile. Charts, search and movie details work without a user ID.

Set `pluginId` to `org.beeplayer.douban-watch-history` and `toolName` to one of the following when calling `plugin_tool_call`.

- `list_interests` filters by `type` and `status`. Use `done`, `mark` or `doing` for `movie`. Use `done` or `mark` for `book` and `done` for `music`.
- `list_collection` takes a `collection` such as `movie_top250` or `tv_hot`. Its tool schema lists all ten available charts.
- `search_subjects` searches movies and TV with a keyword `q`.
- `get_movie_details` takes a Douban movie subject `id`, such as `1889243`.
- `list_watched_movies` lists watched movies.

Lists default to 20 records per page. Pass `nextStart` as `start` to read the next page. A `null` value marks the last page.
