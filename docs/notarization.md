# Set up notarization

When someone opens a Mac app they downloaded, macOS checks that Apple has notarized it, which means scanned it for malware. If so, the app opens after a normal "downloaded from the internet" prompt. If not, macOS blocks it.

You need this for apps that people get from you, such as from your website, GitHub or Homebrew. You don't need it for `rampe init`, `scheme` or `apply`, or to run your app from Xcode.

You need a paid Apple Developer Program membership. Without one, [release without notarization](#without-notarization).

## 1. Turn on Hardened Runtime

Hardened Runtime is a macOS protection that stops other code from tampering with your app while it runs. Apple only notarizes apps that have it.

1. In Xcode, select the project, then the app's target.
2. Open **Signing & Capabilities**, click **+ Capability** and add **Hardened Runtime**.
3. Run the app and check that it still works.

Most apps work the same. An app that loads other developers' plugins, or uses the camera or microphone, needs the matching exception ticked under Hardened Runtime.

Do this once for each app.

## 2. Create a Developer ID certificate

Your team says who you are. Each kind of signing also needs its own certificate from that team: Apple Development is for running the app on your own devices, and Developer ID Application is for giving it to other people outside the App Store.

1. In Xcode, open **Settings > Accounts** and select your team.
2. Click **Manage Certificates**, then **+**, and choose **Developer ID Application**.

If the choice is greyed out, you may not be the team's Account Holder, who is the only one who can create it.

Do this once for each team. Back up the certificate with its private key, because the number you can create is limited.

## 3. Save your credentials for notarization

These let Rampe send the app to Apple as you. They stay in your Mac's keychain, and Rampe never sees the password.

1. Sign in to [account.apple.com](https://account.apple.com), open **App-Specific Passwords** and create one.
2. Run this with your own team ID and Apple ID, and paste the password when it asks:

```bash
xcrun notarytool store-credentials rampe-ABCDE12345 --team-id ABCDE12345 --apple-id you@example.com
```

The name has to be `rampe-` and your team ID, because that's where Rampe looks. Do this once for each team, on each Mac you release from.

## Without notarization

```bash
rampe release MyApp --no-notarize
```

This needs none of the steps above. The app keeps the signature your Xcode project gives it, usually Apple Development, which shows your name to anyone who inspects it.

The first time people open the app, macOS blocks it. Tell them to:

1. Open the app once, and close the warning.
2. Go to **System Settings > Privacy & Security**, scroll down and click **Open Anyway**.

Since macOS 15, right-clicking the app and choosing Open no longer gets around this.

An app that needs a provisioning profile, for example for iCloud or push notifications, would only open on Macs registered with your team. Rampe stops if yours does.

Rampe also stops if the app's signature is missing or broken, because other Macs would say the app is damaged. Check that your project signs the app, and that no build script changes it afterwards.
