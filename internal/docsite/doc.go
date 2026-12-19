// Package docsite checks the documentation site that GitHub Pages builds from
// docs/ with Jekyll (see .github/workflows/pages.yml and docs/_config.yml).
//
// Jekyll cannot run in the Go test suite, so Check catches the mistakes that
// would break the published site while the pages still look fine on GitHub:
//
//   - a relative link in docs/**/*.md that points at a missing file, or out of
//     docs/ (the site is built from docs/ alone, so such a link 404s), or at a
//     #fragment that no heading of the target page makes;
//   - a root-relative link ("/x"), which ignores the site's baseurl;
//   - Liquid markers ("{{" or "{%") in markdown, which Jekyll would try to run;
//   - a link to a file in this repository on GitHub (blob, tree or raw on
//     master) whose file does not exist;
//   - a page listed in docs/_data/nav.yml that does not exist, or a docs page
//     the sidebar does not list (pages in the exclude: list of _config.yml
//     are not published, need no entry and may not be linked);
//   - an internal link or asset in the layouts, includes or the landing page
//     that does not go through relative_url, or whose target does not exist.
//
// Check only reads files. It never builds the site and never uses the network.
package docsite
