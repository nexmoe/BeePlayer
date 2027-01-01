# 豆瓣观影记录

通过 BeePlayer 的 MCP 服务查询豆瓣公开的影视、图书和音乐记录，也可以浏览榜单、搜索影视和查看电影详情。

查询个人记录前，打开 **设置 → 插件设置 → 豆瓣观影记录**，填写用户 ID 或粘贴豆瓣个人主页链接。可以点击 **打开豆瓣「我的」** 找到个人主页。使用榜单、搜索或电影详情无需填写用户 ID。

调用 `plugin_tool_call` 时，`pluginId` 填 `org.beeplayer.douban-watch-history`，`toolName` 填下列工具名。

- `list_interests` 按 `type` 和 `status` 查询个人记录。影视 `movie` 支持看过 `done`、想看 `mark`、在看 `doing`。图书 `book` 支持读过 `done`、想读 `mark`。音乐 `music` 支持听过 `done`。
- `list_collection` 按 `collection` 查询榜单。电影榜单包括 Top250 `movie_top250`、热门 `movie_hot_gaia` 和热映 `movie_showing`。电视剧榜单包括热门 `tv_hot`、国产 `tv_domestic`、美剧 `tv_american`、日剧 `tv_japanese`、韩剧 `tv_korean`、动漫 `tv_animation` 和综艺 `tv_variety_show`。
- `search_subjects` 使用 `q` 搜索电影和电视剧，例如 `星际穿越`。
- `get_movie_details` 使用 `id` 查询电影详情，例如 `1889243`。
- `list_watched_movies` 查询已看影视。

列表默认每页 20 条。把返回的 `nextStart` 传给下次调用的 `start` 即可翻页。`nextStart` 为 `null` 时表示已到最后一页。
