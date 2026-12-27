// The same rows as ../../products/products.go.
const colors = ["Indigo", "Madder", "Weld", "Walnut", "Undyed", "Black & white", "Rust"]
const fabrics = ["twill", "canvas", "linen", "poplin", "flannel"]

export function list() {
	return Array.from({ length: 50 }, (_, i) => {
		const color = colors[i % colors.length], fabric = fabrics[i % fabrics.length]
		return {
			id: i + 1,
			name: `${color} ${fabric}`,
			description: `${fabric} in ${color}, ${110 + (i % 5) * 10} cm wide, from the "${color}" range`,
			price: ((890 + ((i * 137) % 4200)) / 100).toFixed(2),
			stock: (i * 53) % 97,
		}
	})
}
