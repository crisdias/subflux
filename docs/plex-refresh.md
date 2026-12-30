# Refresh Plex after subtitle downloads

Subflux can ask Plex Media Server to refresh an existing movie or episode after a successful automatic or manual subtitle download. It finds the Plex item by the video's full indexed path, then refreshes that item's metadata so Plex can pick up the sidecar subtitle. Plex handles the refresh after accepting the request. [Plex Media Server API](https://developer.plex.tv/pms/)

Set these environment variables on the Subflux server and restart it.

| Variable | Value |
| --- | --- |
| `SUBFLUX_PLEX_URL` | The Plex Media Server URL reachable from Subflux, for example `http://plex:32400` on a private Docker network. |
| `SUBFLUX_PLEX_TOKEN_FILE` | Path inside Subflux to a readable file containing a Plex token with permission to refresh library items. |
| `SUBFLUX_PLEX_TOKEN` | Token supplied as an environment variable if no token file is configured. The file takes precedence when both are set. |
| `SUBFLUX_PLEX_PATH_MAP` | Optional JSON object mapping absolute Subflux media roots to Plex media roots. The longest matching Subflux root applies. |

For example, if Subflux sees `/media/tv/Show/Episode.mkv` and Plex indexes `/library/tv/Show/Episode.mkv`, set `SUBFLUX_PLEX_PATH_MAP` to `{"/media/tv":"/library/tv"}`. Omit the mapping when both services use the same paths. The token is sent in the `X-Plex-Token` header. Use a direct Plex URL and keep the token file private. [Finding your Plex token](https://support.plex.tv/articles/204059436-finding-an-authentication-token-x-plex-token/)

An unset `SUBFLUX_PLEX_URL` disables the integration. If Plex reports an error, the request times out after at most eight seconds, or Plex has yet to index the video, check the Subflux logs. The saved subtitle and its download history are still available.
