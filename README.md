# Rampe

A command line tool that sets up app schemes (dev, prod, staging) and signing in iOS and macOS projects.

Rampe only edits a project's own files. It never builds, runs or releases an app.

**Status:** early. `rampe init` and `rampe apply` work with native Xcode projects.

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

To add a scheme, add it to the file, then apply:

```yaml
  MyApp Dev:
    name: MyApp Dev
    bundle_id: com.example.myapp.dev
```

```bash
rampe apply --dry-run          # show what would change
rampe apply                    # change the Xcode project
```

- `name` is the name people see for the app. It's optional, and the app keeps its current name without it.
- `rampe.yml` wins over what's in Xcode.
- A new scheme gets its own copies of the build configurations, such as `Debug MyApp Dev`, because Xcode ties a bundle ID to a configuration.
- The team is set in every target with automatic signing. Configurations with manual signing are left alone.
- Schemes that aren't in `rampe.yml` are never removed.
- Settings from `.xcconfig` files aren't read.

## Test

```bash
go test ./...
```
