# Build identity

`rencrow-world --build-info` prints this executable's process snapshot and exits before command handling. The HTTP source adds a `build` object to `GET /health/live` or authenticated `GET /health/ready` only when the whole query is exactly `include_build=1`. Default health responses, status codes, and the existing readiness authentication remain unchanged. A development build with no supplied stamp leaves `build_id` and `built_at` empty.

The push-to-main identity workflow builds the declared `cmd/rencrow-world` package for native Ubuntu, Windows, and macOS runners, then uploads each binary with its `.build.json` sidecar. The metadata workflow does not claim WORLD runtime deployment, canonical API adoption, or production integration.

The common build identity contract is documented in [RenCrow_EcoSystem](https://github.com/Nyukimin/RenCrow_EcoSystem/blob/main/docs/build-identity.md).
