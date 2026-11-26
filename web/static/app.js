"use strict";

document.addEventListener("htmx:afterSwap", function (event) {
  if (event.target instanceof HTMLElement && event.target.id === "content") {
    event.target.focus();
  }
});

document.addEventListener("htmx:responseError", function () {
  const notice = document.getElementById("calendar-error");
  if (notice) {
    notice.textContent = "The calendar could not be loaded. Please reload the page.";
    notice.hidden = false;
  }
});
document.addEventListener("htmx:sendError", function () {
  const notice = document.getElementById("calendar-error");
  if (notice) {
    notice.textContent = "Unable to reach the server. Check your connection and reload.";
    notice.hidden = false;
  }
});
