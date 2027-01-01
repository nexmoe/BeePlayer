---
name: video-story
description: "Answer questions about the current video's plot, scenes, dialogue, and characters, or recap what the viewer has watched. Read available subtitles first and help find a matching track when needed."
---

# Discuss the current video

If no player is attached to this chat, ask the user to open the video and use its Agent sidebar.

1. Call `list_transcripts` to find readable text tracks. Prefer a suitable active track, then consider the other tracks, including cached subtitles that are available with display off. Use `select_transcript` with a listed ID if needed. That selection is temporary for this run. Try another suitable track if reading the first fails.
2. Use `get_video_info` to get the playhead for questions about the current scene or what the user has watched. Use `read_transcript` with `startSec` and `endSec` for the relevant interval, then follow `nextOffset` while `hasMore` is true if more lines are needed. For a recap up to the playhead, limit the read and recap to that point. Use `search_transcript` for a known line or name when useful. An empty interval can be a quiet scene. Check nearby cues within the requested scope before concluding the track is unusable.
3. If no usable text track is available and the player supports online search, call `find_online_subtitles`. Start with `{}` so BeePlayer can supply the title, known year, episode, and subtitle preferences. Provide overrides only for facts the user supplied or that are confirmed by the current media. If subtitles have become available while searching, read that track and continue with the original question.
4. Guide the user based on the result. When there is a plausible match, point to the subtitle matches shown in the chat and briefly explain which one fits and why, or say when the version needs checking. A match is an option for the user to review. Use `apply_online_subtitle` only after the user explicitly requests to load or switch a track. If sources are missing or need authorization, point to the subtitle settings. If there is no usable match, offer to refine the search with the original title, year, or episode, or have the user choose Load Subtitle in the player. If the search failed temporarily, offer to retry or load a local subtitle file.

Ground the answer in the cues actually read and link to useful timestamps. Subtitle cues primarily establish dialogue. Say when a visual detail or a plot inference is uncertain. If no readable transcript is available, explain that briefly and offer the appropriate action above before drawing conclusions about the story.
