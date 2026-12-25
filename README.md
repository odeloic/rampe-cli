# Rampe

A command line tool that sets up app schemes (dev, prod, staging) and signing in iOS and macOS projects.

Rampe only edits a project's own files. It never builds, runs or releases an app.

**Status:** early. `rampe init` reads a native Xcode project and prints what it finds. It doesn't change anything yet. Expo and React Native come later.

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
rampe init
```

## Test

```bash
go test ./...
```
