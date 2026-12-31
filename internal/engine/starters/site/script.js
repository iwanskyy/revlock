/** Says hello in a way that fits the time of day. */
export function greeting(hour) {
  return hour < 5 ? "Good night" : hour < 12 ? "Good morning" : hour < 18 ? "Good afternoon" : "Good evening";
}

if (typeof document !== "undefined") {
  document.querySelector("#greeting").textContent = greeting(new Date().getHours()) + ".";
}
