# TODO

Left out on purpose. Each item: the fact, then the next action.

## Content for search and AI answers

Visible facts on the page count for more than metadata. The venue facts are
already in the structured data (`seo/`, `site/`); the pages do not say them
yet.

- [ ] `/bryllup`: weddings, the most searched use. Rooms and guest numbers
      (Låven 100, Fjøset 68), what is included, how to book. Code only, as
      the fixed pages are; add it to the sitemap and `llms.txt`. No prices.
- [ ] A practical-info page (`/praktisk-info`): address, parking, how to get
      there, capacity, accessibility, contact. The same facts as the
      `LocalBusiness`/`EventVenue` JSON-LD.
- [ ] Front page text: a short paragraph that says what the place is and
      where (Tjølling, Larvik), above the fold.
- [ ] An English summary page for visitors from abroad, linked from the
      footer, with `hreflang` on both sides.

## Off-site

- [ ] Google Business Profile: claim or verify, same name, address, phone
      and categories as the site; link to the site.
- [ ] Bing Places: the same, or import from Google.
- [ ] Ask guests for reviews (Google); answer them.
- [ ] Directory listings (venue and wedding directories, the municipality's
      and the region's tourism pages) with the same name, address and phone.

## Settings to look up

- [ ] Umami site id for the main domain: the beta has a site of its own.
      Create the main domain's on umami.kradalby.no and set
      `services.asparges.umamiSiteId` to it at cutover.
- [ ] Font licence: Cardillac is a commercial font, served from the binary.
      Confirm the web licence covers self-hosting.

## Hardening

- [ ] vips children run as the service user: a compromised decoder reaches
      the database, `originals/` and the tsnet state. Run them as a user of
      their own, or in a sandbox that sees only their input and output.
- [ ] The binary is built with cgo (`CGO_ENABLED=1`, the nixpkgs default),
      which rules out dropping ambient capabilities process-wide
      (`syscall.AllThreadsSyscall`); `images` drops them per child instead.
      Decide whether the build needs cgo.
- [ ] Move to a new repository with fresh history (this one carries the old
      site's photos in its history), then rename the Go module's GitHub
      repository to match `github.com/kradalby/asparges`.

## Not yet tested

- [ ] HTTPS on the real tailnet: the tsnet node's certificate
      (`https://asparges-beta.dalby.ts.net`). The VM test uses plain HTTP.
- [ ] Safari and iOS on a real device: the admin (photo upload from the
      camera roll, the cropper by touch) and the gallery's swipe. The browser
      suites use Playwright's WebKit, not Safari.
- [ ] The beta on `core.oracldn` (aarch64) against the checklist in
      [docs/deploy.md](docs/deploy.md#7-verify--after-a-deploy), with its
      build time and memory peak.

## Known limits

- [ ] A photo over about 34 times taller than wide (a long screenshot, a
      poster strip) is refused as `unsupported_type`: WebP and AVIF stop at
      16383 px a side, and even its 480 px wide size is taller. Give it a
      reason code and a text of its own if it ever happens.
- [ ] Crops are not redaction. Every built size of every stored photo is
      served to whoever has its `/img/` address, drafts and unused photos
      too. The addresses are keyed with `image.key` per crop, so a crop no
      page links (the whole frame of a photo shown only as a card, banner or
      share picture) cannot be worked out from the ones pages do link; every
      size of a linked crop can, wider ones included. But a photo
      shown whole anywhere (the gallery, an event's poster or its further
      photos, and their lightbox) is public whole, and an address once shown
      keeps working after the photo leaves that page. A photo that must not
      be seen has to be deleted, not cropped.
- [ ] On iPad, unsaved edits are lost when the tab is closed: all of a
      published event's (saving would put them live), and on a draft the
      words typed for its photos (the hidden-tab save keeps only the
      event's own fields). Keep the unsaved form in the browser and offer
      it back.
- [ ] In the admin, with unsaved text, a jump of two or more history
      entries at once (a long press on Back, the history list) answered
      with «Bli her og lagre» leaves the browser's place in its history off:
      the next Back lands further back than expected. No text is lost.
- [ ] Headings in `text-tre` on the tinted public background have a contrast
      of 3.0, under WCAG AA for text below large size. Darken the colour or
      the background where headings sit.
- [ ] A photo that fails before its sizes are built (original missing,
      unreadable) shows in the log and the admin, but in no metric:
      `asparges_images_build_errors_total` counts failed builds only. Count
      failed photos in a gauge and alert on it.

## After the cutover

- [ ] Remove `asparges import` and what only it uses: `cmd/asparges/import.go`
      and its test and `testdata/oldsite`, `site.ParseLegacyTime`,
      `FindOrCreatePhotographer` and the `EnsurePhotographer` query, the
      YAML module. Its users first: the gallery suite, `vm-basic`,
      `hardening-smoke` and the README's local loop need another way to
      fill a data directory (`serve --dev --e2e-fixtures` and its
      `/__reset`, or a script against the admin API).

## Content for the owners to check

- [ ] "Vårkonsert med Black & Lekker" (2026) is a draft: its only photo is
      393 px wide, under the 480 px minimum. Find a larger photo, then
      publish.
- [ ] Photo descriptions written during the import (every gallery photo
      that had none): read them, correct names and places.
- [ ] Photographer names and links, as imported from the old site.
- [ ] Event dates, times and "ca." notes the import moved into the text
      where the old free-text time was not a clock time.
