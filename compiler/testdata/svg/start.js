// Starts the island on the page of app.go.
import { activate } from "@weftwood/runtime";
import "./traps_weft.client.ts";

activate(document.querySelector("[data-island]"));
