"use client"

import { useState } from "react"

export function Add({ name }: { name: string }) {
	const [count, setCount] = useState(0)
	return (
		<div>
			<button type="button" aria-label={`Add ${name}`} onClick={() => setCount((n) => n + 1)}>Add</button>
			<output>{count}</output>
		</div>
	)
}
