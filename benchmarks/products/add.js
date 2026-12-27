document.addEventListener("click", (event) => {
	const button = event.target.closest("button[data-add]")
	if (button) button.nextElementSibling.textContent++
})
