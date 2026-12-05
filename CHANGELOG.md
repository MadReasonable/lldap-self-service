# Changelog

Before 1.0, a minor release can change config keys.

## [0.2.1] - 2026-12-05

### Added

- `page.favicon`: an image file that the service serves at `/favicon.ico` and that all pages link to, with optional `sizes`. It is written as a list, but takes one icon for now.

## [0.2.0] - 2026-12-04

### Added

- Page text, `page.signup` and `page.signup_confirmation`: each page's heading, tab title, button labels, sign-in line and message, and blocks above and below, given as plain text in the config or as a file of HTML, with placeholders for the username, email address, display name, sign-in link and the line the password program wrote.
- `page.sources.images`, `page.sources.fonts` and `page.sources.stylesheets`: where the pages may load each kind from, as lists of `self`, an origin such as `https://cdn.example.com`, or `data`. Each defaults to `[self]`, where before the pages could load none.
- `page.assets.directory` and `page.assets.url_path`: a directory of files, such as a logo, a font or a stylesheet, that the service serves beside the pages, at `/assets` unless `url_path` gives another path.
- The pages can be restyled with CSS: eleven variables, such as `--accent-color` and `--width`, and named parts of the page to select, listed in the README. Any rule of yours wins over the pages' default styles.
- `page.stylesheet.file` and `page.stylesheet.mode`: a file of CSS that the service puts into both pages, added to the default styles with `merge`, or in place of them with `replace`.

### Changed

- **Breaking:** `title` is now `page.signup.title`; a config that still has `title` is a config error, an unknown key, and the service does not start.
- The pages' markup has a `<main>`, the page's name on `<body>`, and a wrapper around each field; they look as before. A hint's parentheses now come from CSS.
- The confirmation page shows the username as the person typed it, capitals included, where it showed the lower-cased username LLDAP stores.
- The confirmation page, shown after a completed signup, has a heading of its own, "Account created" unless `page.signup_confirmation.title` gives another, in place of the form's.
- The Sign up button is filled and as wide as the form, and while a signup is sent it is disabled and shows a spinner and "Creating your account...", so a slow signup is not sent twice.

## [0.1.0] - 2026-12-02

The first release: a signup form that lets people create their own LLDAP account.

### Added

- A signup form whose fields are LLDAP attributes, `signup.form`, with a photo stored as LLDAP's `avatar`; a signup creates the user with no password and adds the groups and attributes the config names.
- The password step, `password.method`: LLDAP's own reset email, Authelia's, a custom command, a password typed on the form and set through LLDAP's LDAP port, or nothing; `password.on_failure` says whether a failed step deletes the user.
- Cleanup, which deletes signups that still match a pending rule of group and attribute conditions after `cleanup.after`.
- Hooks, custom commands run before and after each signup and each deletion by cleanup.
- HTTPS served by the service itself, `tls`: plain HTTP and HTTPS on one port, HTTPS only with plain requests redirected, or HTTPS on an address of its own.
- Reloading the config and the certificate on `SIGHUP`, keeping the running config if the new one fails.
- Limits on signup attempts per client address and in total, behind trusted reverse proxies.
- The commands `serve`, `setup-lldap`, which creates the attributes and groups the config names in LLDAP, `check`, `show-config`, which prints the config as the service uses it, `health` and `version`.
- Static binaries for Linux, macOS and Windows, and an image for linux/amd64 and linux/arm64 at `ghcr.io/madreasonable/lldap-self-service`, whose health check runs `lldap-self-service health`.
