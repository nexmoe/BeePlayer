# Cast

1. Open a local video or a direct HTTP(S) media link. Connect the TV and BeePlayer to the same local network.
2. Open **Cast** in the playback controls to find nearby devices. Allow local network access if asked.
3. Choose your receiver to send the media. BeePlayer pauses local playback after the receiver accepts it. Keep using the player’s play button and timeline to control the TV. Open Cast again to disconnect.

On macOS, choose **AirPlay…** from the Cast device list and select a TV in the system picker. If prompted, enter the code displayed on the TV. Playback uses macOS-supported media formats such as MP4.

**Find devices** lists DLNA MediaRenderer and Chromecast receivers. On macOS, AirPlay devices appear in the system picker. On other platforms, the list also includes classic AirPlay receivers that use HTTP. The receiver must decode the file itself. Seeking and playback progress depend on the receiver. No transcoding, separate subtitle files, local streaming playlists or custom HTTP headers.

BeePlayer shares local files with the selected device for DLNA, Chromecast and classic AirPlay. macOS handles media delivery for AirPlay 2. Direct network URLs include their query parameters. Choose a trusted receiver. Stopping or disabling Cast ends the session.
