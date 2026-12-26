const plants = [["Aloe Vera", 249, true], ["Tulsi", 99, true], ["Bonsai Ficus", 1249, true], ["Fern", 149, false]];
const $ = (id) => document.getElementById(id);
const basket = JSON.parse(localStorage.getItem("basket") || "[]");

function add(name) {
  basket.push(name);
  localStorage.setItem("basket", JSON.stringify(basket));
  drawBasket();
}

function drawBasket() {
  $("count").textContent = basket.length;
  $("lines").replaceChildren(...basket.map((name) => {
    const li = document.createElement("li");
    li.innerHTML = `<span>${name}</span> <button>Remove</button>`;
    return li;
  }));
}

function draw() {
  const q = $("q").value.trim().toLowerCase();
  const shown = plants.filter((p) => p[0].toLowerCase().includes(q))
    .sort((a, b) => ($("s").value === "Name" ? a[0].localeCompare(b[0]) : a[1] - b[1]));
  $("grid").replaceChildren(...shown.map(([name, price, inStock]) => {
    const card = document.createElement("div");
    card.className = "card";
    card.innerHTML = `<h2>${name}</h2><div class="row"><span>Price</span> <b>₹${price}</b></div>` +
      (inStock ? `<button>Add to basket</button>` : `<div class="sold">Out of stock</div>`);
    card.querySelector("button")?.addEventListener("click", () => add(name));
    return card;
  }));
}

$("q").addEventListener("keyup", draw);
$("s").addEventListener("change", draw);
draw();
drawBasket();
