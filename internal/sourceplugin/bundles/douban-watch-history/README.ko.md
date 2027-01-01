# 더우반 시청 기록

BeePlayer의 MCP 서버에서 더우반의 공개 영화·도서·음악 기록, 영화 및 TV 순위, 작품 검색, 영화 상세 정보를 조회할 수 있습니다.

설치한 뒤 **설정 → 플러그인 설정 → 더우반 시청 기록**을 열어 사용자 ID나 프로필 URL을 입력하세요. **더우반 마이 페이지 열기**로 프로필을 찾을 수 있습니다.

`plugin_tool_call`의 `pluginId`에 `org.beeplayer.douban-watch-history`를 지정하고 사용할 도구를 선택하세요.

- `list_interests`는 `type`과 `status`로 기록을 조회합니다. `movie`는 `done`, `mark`, `doing`, `book`은 `done`, `mark`, `music`은 `done`을 사용할 수 있습니다.
- `list_collection`은 `movie_top250`, `tv_hot` 등의 `collection` 값으로 순위를 조회합니다.
- `search_subjects`는 검색어 `q`로 영화와 TV 프로그램을 찾습니다.
- `get_movie_details`는 영화 ID `id`로 상세 정보를 조회합니다.
- `list_watched_movies`는 시청한 영화 목록을 조회합니다.

순위, 검색, 영화 상세 정보에 사용자 ID는 필요하지 않습니다. 한 페이지에 기본 20개를 조회합니다. 다음 페이지는 `nextStart`를 다음 호출의 `start`로 전달하세요. `null`이면 마지막 페이지입니다.
