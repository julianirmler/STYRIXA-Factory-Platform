// Mobile-Menü: schließt beim Klick außerhalb (ohne JS über details/summary bedienbar).
document.addEventListener("click", function (e) {
  var m = document.querySelector("details.menu");
  if (m && !m.contains(e.target)) { m.open = false; }
});
