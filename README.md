# Rampe

A command line tool that sets up app schemes (dev, prod, staging) and signing in iOS and macOS projects.

Rampe only edits a project's own files. It never builds, runs or releases an app.

**Status:** early. `rampe init` creates a starter `rampe.yml`. Nothing applies that file to the project yet.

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

This creates `rampe.yml`. If the folder has an `.xcodeproj`, its team, schemes and bundle IDs are filled in:

```yaml
team: ABCDE12345
schemes:
  MyApp:
    bundle_id: com.example.myapp
```

`init` never overwrites an existing `rampe.yml`.

## Test

```bash
go test ./...
```
