// The only script on the site: opens and closes the docs sidebar on narrow
// screens. Everything works without it; the sidebar is then always shown.
document.addEventListener("DOMContentLoaded", function () {
  var button = document.querySelector(".nav-toggle");
  if (!button) return;
  document.body.classList.add("has-nav-toggle");
  button.addEventListener("click", function () {
    var open = document.body.classList.toggle("nav-open");
    button.setAttribute("aria-expanded", open ? "true" : "false");
  });
});
