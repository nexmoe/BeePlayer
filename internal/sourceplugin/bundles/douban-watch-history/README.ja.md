# 豆瓣の視聴履歴

BeePlayer の MCP サーバー経由で、豆瓣の公開された映画・本・音楽の記録、映画とテレビのランキング、作品検索、映画の詳細を利用できます。

インストール後、**設定 → プラグイン設定 → 豆瓣の視聴履歴** を開き、ユーザー ID かプロフィール URL を入力します。**豆瓣のマイページを開く** からプロフィールを確認できます。

`plugin_tool_call` で `pluginId` に `org.beeplayer.douban-watch-history` を指定し、利用するツールを選びます。

- `list_interests` は `type` と `status` で記録を絞り込みます。`movie` は `done`・`mark`・`doing`、`book` は `done`・`mark`、`music` は `done` を指定できます。
- `list_collection` は `collection` でランキングを選びます。たとえば `movie_top250` や `tv_hot` を指定できます。
- `search_subjects` はキーワード `q` で映画やテレビ番組を検索します。
- `get_movie_details` は映画の ID `id` で詳細を取得します。
- `list_watched_movies` は鑑賞済み映画の一覧を取得します。

ランキング、検索、映画の詳細にユーザー ID は不要です。初期設定では 1 ページに 20 件を取得します。次のページには `nextStart` を `start` に指定します。`null` は最終ページです。
