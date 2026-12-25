# Rampe

A command line tool that sets up app schemes (dev, prod, staging) and signing in iOS and macOS projects, and releases Mac apps.

Everyday builds and runs stay in Xcode. Rampe only builds an app to release it.

**Status:** early. Rampe works with native Xcode projects, and `rampe release` only with Mac apps that people download from you. The App Store and TestFlight aren't supported yet.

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

## Release a Mac app

```bash
rampe release MyApp                                # same version, next build number
rampe release MyApp --version 1.3.0
rampe release MyApp --version "$(date +%Y.%m.%d)"  # any version works
rampe release MyApp --build 202612251908 -o ~/Desktop
rampe release MyApp --version 1.3.0 --tag v1.3.0   # pick the git tag yourself
```

```
MyApp 1.2.0, build 41 → 42
  ✓ archived
  ✓ exported and signed
  ✓ notarized by Apple
  ✓ numbers saved to MyApp.xcodeproj
  ✓ committed and tagged v1.2.0-42
```

You get `MyApp-1.2.0-42.zip` in `dist`, or in the folder you give with `-o` or `--output-dir`. The archive goes to Xcode's Organizer.

- Rampe adds 1 to a build number that is a whole number. For any other, pass `--build`.
- The project changes only once the app is finished, so a failed release leaves it as it was.
- If something goes wrong after Apple accepted the app, Rampe keeps the app and tells you where.
- In a git project, Rampe refuses to start with uncommitted changes, then commits the new numbers and tags the commit. Zips from earlier releases don't count as changes. If anything else changes while the app is being archived, Rampe finishes the app but doesn't commit or tag. Without git, it skips all of that.
- The tag is `v<version>-<build>`, or the name you give with `--tag`. Use `--tag` when two apps in one repository have the same version and build number.
- The app is uploaded to Apple's notary service, which checks it so that it opens without a warning.
- Manual signing with a provisioning profile isn't supported.
- Projects that need an `.xcworkspace`, such as those with CocoaPods, aren't supported.

### Where the version lives

The version and build number are `MARKETING_VERSION` and `CURRENT_PROJECT_VERSION` in your Xcode project. `--version` and `--build` change them there, and the git tag only records what you released. `rampe.yml` has no version.

- All schemes of an app share its version and build number, unless you gave them different ones in Xcode. The app's extensions and tests change with it.
- If several apps take a number from the project's own settings, releasing one of them changes it for all. Give an app its own number in its target to avoid that. If the change would give another app and its extensions different numbers, Rampe sets the new one only on the app you release.
- Rampe doesn't change `.xcconfig` files. If a number that has to change comes from one, or from a variable such as `$(APP_VERSION)`, Rampe stops before building and names the setting. Edit it yourself, then pass the same numbers with `--version` and `--build`.
- If an extension or test target takes its number from an `.xcconfig` file, Rampe leaves it alone and tells you. The app you release still has the new number everywhere.

### Publish it on GitHub

Rampe never pushes. After a release, push the commit and its tag, then attach the zip to a GitHub release:

```bash
git push origin HEAD v1.2.0-42
gh release create v1.2.0-42 dist/MyApp-1.2.0-42.zip --verify-tag
```

### Set up once

Rampe checks for these before it starts, and tells you what's missing:

1. Xcode, and Hardened Runtime turned on in the app's Signing & Capabilities.
2. A Developer ID Application certificate. In Xcode, open Settings > Accounts, select your team, click Manage Certificates, then +. Only the team's Account Holder can create one.
3. Credentials for notarization, saved in your keychain. Create an app-specific password on [account.apple.com](https://account.apple.com), then run this with your own team ID and Apple ID:

```bash
xcrun notarytool store-credentials rampe-ABCDE12345 --team-id ABCDE12345 --apple-id you@example.com
```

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
