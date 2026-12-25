# Rampe

A command line tool that sets up app schemes (dev, prod, staging) and signing in iOS and macOS projects.

Rampe only edits a project's own files. It never builds, runs or releases an app.

**Status:** early. `rampe init`, `rampe scheme` and `rampe apply` work with native Xcode projects.

## Install from source

You need Go 1.24 or later, with `~/go/bin` on your `PATH`.

```bash
git clone git@github.com:odeloic/rampe-cli.git && cd rampe-cli
go install ./cmd/rampe
```

Run the same `go install` again after changing the code.

## Use

```bash
cd path/to/your-app
rampe init                     # or: rampe init --team ABCDE12345
```

This creates `rampe.yml`. If the folder has an `.xcodeproj`, its team, schemes, app names and bundle IDs are filled in:

```yaml
team: ABCDE12345
schemes:
  MyApp:
    name: MyApp
    bundle_id: com.example.myapp
```

`init` never overwrites an existing `rampe.yml`.

Add a scheme, then apply:

```bash
rampe scheme add "MyApp Dev" --bundle-id com.example.myapp.dev --name "MyApp Dev"
rampe scheme list
rampe apply --dry-run          # show what would change
rampe apply                    # change the Xcode project
```

`rampe scheme remove "MyApp Dev"` takes a scheme out again. The `scheme` commands only read or change `rampe.yml`, and you can edit the file by hand instead.

- `name` is the name people see for the app. It's optional, and the app keeps its current name without it.
- `rampe.yml` wins over what's in Xcode.
- A new scheme gets its own copies of the build configurations, such as `Debug MyApp Dev`, because Xcode ties a bundle ID to a configuration.
- The team is set in every target with automatic signing. Configurations with manual signing are left alone.
- Schemes that aren't in `rampe.yml` are never removed from Xcode, so a scheme you applied stays there after `scheme remove`.
- Settings from `.xcconfig` files aren't read.

## Test

```bash
go test ./...
```

## Release a new version

Versions are git tags, such as `v0.1.0`. There's no version number to edit in the code. From an up-to-date `main`:

```bash
git tag v0.1.0
git push origin v0.1.0
```

GitHub Actions then runs the tests, builds one macOS binary for Apple silicon and Intel, and publishes a GitHub release with notes made from the merged pull requests. `rampe version` prints the tag it was built from.

While Rampe is on `0.x`, raise the middle number for new features and breaking changes, and the last number for fixes.
