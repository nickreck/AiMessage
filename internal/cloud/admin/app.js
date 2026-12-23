"use strict";

// The Guild usage dashboard's glue. htmx loads the views the service renders; this script keeps
// the GitHub token in this tab's sessionStorage, sends it with the dashboard request only, and
// picks which view and notice show. It writes text only, never markup.

const TOKEN_KEY = "guild-admin-token";
const DASHBOARD = "/admin/dashboard";
const SIGNED_OUT = "Your GitHub sign-in has ended. Sign in again to go on.";
const UNREACHABLE = "GitHub or the Guild cloud can't be reached right now. Try again in a minute.";

const $ = (id) => document.getElementById(id);
const token = () => sessionStorage.getItem(TOKEN_KEY);
const refresh = () => htmx.trigger(document.body, "guild:refresh");

function showNotice(text, retry = false) {
  $("notice").hidden = !text;
  $("notice-text").textContent = text;
  $("notice-retry").hidden = !retry;
}

function showView(view) {
  $("signin").hidden = view !== "signin";
  $("dashboard").hidden = view !== "dashboard";
  $("sign-out").hidden = view === "signin";
  if (view !== "dashboard") $("updated").textContent = "";
}

// showSignIn puts the sign-in card back at its start, with message as the notice.
function showSignIn(message = "") {
  showView("signin");
  showNotice(message);
  const start = $("signin-start").content.cloneNode(true);
  if (message) start.querySelector("button").textContent = "Start again";
  $("signin-body").replaceChildren(start);
  htmx.process($("signin-body"));
}

function signOut() {
  sessionStorage.removeItem(TOKEN_KEY);
  $("dashboard").replaceChildren();
  showSignIn();
}

// errorText is the reason in the service's {"error", "code"} answer.
function errorText(xhr) {
  try {
    return JSON.parse(xhr.responseText).error || xhr.statusText;
  } catch {
    return xhr.statusText || "Something went wrong.";
  }
}

function onFailure(evt) {
  const xhr = evt.detail.xhr;
  const status = evt.type === "htmx:sendError" ? 0 : xhr.status;
  const text = status === 0 || status === 503 ? UNREACHABLE : errorText(xhr);
  if (evt.detail.pathInfo.requestPath !== DASHBOARD) return showSignIn(text);
  if (status === 401) {
    sessionStorage.removeItem(TOKEN_KEY);
    return showSignIn(SIGNED_OUT);
  }
  if (status === 403) {
    showView("message");
    return showNotice(`This GitHub account can't see the statistics: ${errorText(xhr)}. ` +
      "Sign out to use another account.");
  }
  if ($("dashboard").hidden) showView("message");
  showNotice(text, true);
}

document.addEventListener("htmx:confirm", (evt) => {
  if (evt.detail.path !== DASHBOARD) return;
  if (!token()) {
    evt.preventDefault();
    if ($("signin").hidden) showSignIn();
  } else if (document.visibilityState !== "visible") {
    evt.preventDefault();
  }
});

document.addEventListener("htmx:configRequest", (evt) => {
  if (evt.detail.path === DASHBOARD) evt.detail.headers.Authorization = "Bearer " + token();
});

// A dashboard that arrives after signing out is not shown.
document.addEventListener("htmx:beforeSwap", (evt) => {
  if (evt.detail.target === $("dashboard") && !token()) evt.detail.shouldSwap = false;
});

document.addEventListener("htmx:afterSwap", (evt) => {
  showNotice("");
  if (evt.detail.target === $("dashboard")) showView("dashboard");
});

document.addEventListener("htmx:responseError", onFailure);
document.addEventListener("htmx:sendError", onFailure);

document.addEventListener("guild:signed-in", (evt) => {
  sessionStorage.setItem(TOKEN_KEY, evt.detail.token);
  refresh();
});

document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "visible" && token()) refresh();
});

$("sign-out").addEventListener("click", signOut);
$("notice-retry").addEventListener("click", refresh);
