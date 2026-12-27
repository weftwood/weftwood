// Package products has the rows that every app shows. next/app/products.ts makes
// the same ones.
package products

import (
	_ "embed"
	"fmt"
)

type Product struct {
	ID          int
	Name        string
	Description string
	Price       string
	Stock       int
}

var (
	colors  = []string{"Indigo", "Madder", "Weld", "Walnut", "Undyed", "Black & white", "Rust"}
	fabrics = []string{"twill", "canvas", "linen", "poplin", "flannel"}
)

// List makes the rows again for each request, as if they came from a database.
func List() []Product {
	list := make([]Product, 50)
	for i := range list {
		color, fabric := colors[i%len(colors)], fabrics[i%len(fabrics)]
		cents := 890 + i*137%4200
		list[i] = Product{
			ID:          i + 1,
			Name:        color + " " + fabric,
			Description: fmt.Sprintf("%s in %s, %d cm wide, from the \"%s\" range", fabric, color, 110+i%5*10, color),
			Price:       fmt.Sprintf("%d.%02d", cents/100, cents%100),
			Stock:       i * 53 % 97,
		}
	}
	return list
}

// Script makes the buttons work in the apps whose tool has nothing for it.
//
//go:embed add.js
var Script []byte
