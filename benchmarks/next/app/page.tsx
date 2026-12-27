import { Add } from "./add"
import { list } from "./products"

// Render for each request, like the other apps.
export const dynamic = "force-dynamic"

export default function Page() {
	return (
		<main>
			<h1>Fabric</h1>
			<table>
				<thead><tr><th>Name</th><th>Description</th><th>Price</th><th>Stock</th><th>Order</th></tr></thead>
				<tbody>
					{list().map((p) => (
						<tr key={p.id} className={p.stock < 10 ? "row low" : "row"}>
							<td>{p.name}</td><td>{p.description}</td><td>{p.price}</td><td>{p.stock}</td><td><Add name={p.name} /></td>
						</tr>
					))}
				</tbody>
			</table>
		</main>
	)
}
