# igloo

## Releases

- Only bump the version when asked. It's `Version` in `internal/about/about.go`.
- Make the bump its own commit: "Bump the version to X.Y.Z".
- Always tag that commit and push the tag, without asking:

  ```
  git tag -a vX.Y.Z -m "igloo X.Y.Z"
  git push origin vX.Y.Z
  ```
