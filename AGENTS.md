## Desktop development and testing

- 用户要求启动或重启 Dev 时使用 README 中的 MyGo dev 命令，保留热更新。不要直接运行 .mygo/dev 中的应用。
- 桌面自动化和大屏测试用 `sh scripts/test-desktop.sh` 或 `sh scripts/test-desktop.sh --tv`。测试 CLI 设置 `BEEPLAYER_DESKTOP_TEST=1`。只停止自己启动的测试进程，不要关闭、激活或重启用户的 Dev。
- 需要在后台修改源码且不能触发用户 Dev 热更新时，使用独立 worktree。
