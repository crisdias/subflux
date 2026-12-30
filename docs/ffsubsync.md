# Optional ffsubsync audio alignment

Build the fork from the checkout containing these files. The optional image includes ffsubsync 0.5.1, Python 3.12 and the same FFmpeg tools as the default image. The default image keeps the built-in audio aligner.

## Docker

Set your config and media mounts in compose.yaml first. Run these commands from this repository.

```sh
docker compose -f compose.yaml -f compose.ffsubsync.yaml build subflux
docker compose -f compose.yaml -f compose.ffsubsync.yaml up -d subflux
```

The equivalent standalone build is `docker build --target ffsubsync -t subflux-ffsubsync:local .`. For a native installation, install the locked dependencies into a Python 3.12 virtual environment with `python -m pip install --require-hashes -r requirements-ffsubsync.txt`. Put its bin directory, ffmpeg and ffprobe on the server's PATH. Check `ffsubsync --version` as the service user.

## Settings

To use ffsubsync for manual audio sync, turn on `use_ffsubsync`. To enable it on eligible downloads as well, use all three settings below.

```yaml
post_processing:
  sync_subtitles: true
  audio_sync_fallback: true
  use_ffsubsync: true
```

The automatic flow tries an embedded reference first. Audio alignment uses the first audio track, which may be a dub. Forced subtitles, file hash matches and high-scoring automatic matches retain their existing skip rules. Use the manual preview before saving a questionable match. This integration applies a constant shift, so it cannot repair different edits of a video or drift from a different frame rate.

The process needs writable temporary space. Invalid results, offsets beyond 60 seconds and failed runs leave the input timing intact. Turn off `use_ffsubsync` to return to the native audio aligner. These settings do not schedule a daily rescan of existing subtitles.
