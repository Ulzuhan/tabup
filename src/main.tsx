/**
 * The browser entry point: one bundle for every page.
 *
 * Go decides which page this is and writes it on `#app` (`data-page`), together with
 * whatever the page used to get from the server — the session, the trip id, the
 * invitation. There is no client router: every route is a request Go answers, so a page
 * that does not exist is a real 404 and never a blank screen of this app.
 */
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import "./app/fonts.css";
import "./app/globals.css";

import { App } from "./app/app";
import { readPageConfig } from "./app/config";
import { loadPage } from "./app/routes";

const root = document.getElementById("app");
if (root) {
  const config = readPageConfig(root);
  loadPage(config.page)
    .then((Page) => {
      // `createRoot`, not `hydrateRoot`: what Go put inside `#app` is the page for
      // somebody without JavaScript (and the landmarks the suites read). React draws
      // the same page over it instead of adopting markup it did not write.
      createRoot(root).render(
        <StrictMode>
          <App config={config} Page={Page} />
        </StrictMode>
      );
    })
    .catch(() => {
      // The page's chunk did not arrive (a deploy replaced it, or the network went).
      // What Go painted stays, which for the pages that matter without JavaScript is
      // the whole page.
      console.warn("TabUp: this page could not be started");
    });
}
