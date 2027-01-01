// Package client embeds the Weftwood browser runtime so Go tools can bundle it
// without Node.js or a node_modules directory.
package client

import _ "embed"

// ImportPath is the module specifier island code uses to import the runtime.
const ImportPath = "@weftwood/runtime"

// Source is the runtime's ES module source (client/src/index.js).
//
//go:embed src/index.js
var Source string

// DOMImportPath is the module specifier for compiler-only DOM helpers.
const DOMImportPath = ImportPath + "/dom"

// DOMSource is the compiler's DOM binding module.
//
//go:embed src/dom.js
var DOMSource string

// NavImportPath is the module specifier for enhanced navigation.
const NavImportPath = ImportPath + "/nav"

// NavSource is the enhanced navigation module (client/src/nav.js).
//
//go:embed src/nav.js
var NavSource string

// FieldsSource keeps what people typed while nav.js changes the page
// (client/src/fields.js). Only nav.js imports it.
//
//go:embed src/fields.js
var FieldsSource string

// ShaderImportPath is the module specifier for the WebGL2 shader runtime.
const ShaderImportPath = ImportPath + "/shader"

// ShaderSource is the shader runtime module (client/src/shader.js).
//
//go:embed src/shader.js
var ShaderSource string

// LateImportPath is the module specifier for streaming late sections.
const LateImportPath = ImportPath + "/late"

// LateSource is the streaming late-section module (client/src/late.js).
//
//go:embed src/late.js
var LateSource string

// CalcImportPath is the module specifier for the outputs with weft:calc.
const CalcImportPath = ImportPath + "/calc"

// CalcSource is the module that computes them (client/src/calc.js).
//
//go:embed src/calc.js
var CalcSource string

// StyleImportPath is the module specifier for styles from data. With ".css?" and
// the names of CSS variables, it is the stylesheet for them.
const StyleImportPath = ImportPath + "/style"

// StyleSource sets the variables in browsers that the stylesheet does not work in
// (client/src/style.js).
//
//go:embed src/style.js
var StyleSource string

// LiveImportPath is the module specifier for live blocks.
const LiveImportPath = ImportPath + "/live"

// LiveSource is the module that keeps live blocks up to date (client/src/live.js).
//
//go:embed src/live.js
var LiveSource string

// RowsImportPath is the module specifier for the rows of forms.
const RowsImportPath = ImportPath + "/rows"

// RowsSource is the module that adds and removes rows (client/src/rows.js).
//
//go:embed src/rows.js
var RowsSource string

// ServerImportPath is the module specifier for calls of Go functions.
const ServerImportPath = ImportPath + "/server"

// ServerSource is the module for calls of Go functions (client/src/server.js).
//
//go:embed src/server.js
var ServerSource string

// Types declares the modules above, and the files that scripts can import, for
// TypeScript.
//
//go:embed src/types.d.ts
var Types string

// DevImportPath is the module specifier that weft dev adds to island modules.
const DevImportPath = ImportPath + "/dev"

// DevSource keeps the state of islands across development reloads
// (client/src/dev.js).
//
//go:embed src/dev.js
var DevSource string
