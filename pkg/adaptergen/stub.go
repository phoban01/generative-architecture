package adaptergen

import (
	"fmt"
	"go/token"
	"go/types"
	"sort"
)

// GenerateInterfaceStub emits a file of package pkg defining a stub of the
// Go interface iface: a struct with no fields whose every method returns
// zero values and performs nothing. A replay embeds the stub in the
// interface's proxy, so a gated call released with a success outcome
// performs no real call, and an ungated method of the same interface
// returns zero values instead of reaching the implementation (ADR-0016):
//
//	type <Iface>Stub struct{}
//	var _ <Iface> = <Iface>Stub{}
//
// The file imports the interface's package, so iface must be exported.
func GenerateInterfaceStub(pkg string, iface *types.Named) ([]byte, error) {
	if err := validPackage(pkg); err != nil {
		return nil, err
	}
	if iface == nil || iface.Obj().Pkg() == nil {
		return nil, fmt.Errorf("interface stub needs a named interface of a package")
	}
	it, ok := iface.Underlying().(*types.Interface)
	if !ok {
		return nil, fmt.Errorf("%s is not an interface", iface.Obj().Name())
	}
	if iface.TypeParams().Len() > 0 {
		return nil, fmt.Errorf("interface %s is generic; generic interfaces are not supported", iface.Obj().Name())
	}
	name := iface.Obj().Name()
	if !token.IsExported(name) {
		return nil, fmt.Errorf("interface %s is not exported from %s", name, iface.Obj().Pkg().Path())
	}
	q := &proxyQualifier{byPath: map[string]string{}, aliases: map[string]bool{}}
	embedded := types.TypeString(iface, q.qualify)
	var methods []proxyMethod
	for i := 0; i < it.NumMethods(); i++ {
		fn := it.Method(i)
		if !fn.Exported() {
			return nil, fmt.Errorf("interface %s: method %s is not exported", name, fn.Name())
		}
		methods = append(methods, proxyMethodOf(fn, "", q))
	}
	sort.Slice(methods, func(i, j int) bool { return methods[i].Name < methods[j].Name })
	var imports []proxyImport
	for path, alias := range q.byPath {
		imports = append(imports, proxyImport{Alias: alias, Path: path})
	}
	sort.Slice(imports, func(i, j int) bool { return imports[i].Path < imports[j].Path })
	return render("interface stub", stubTemplate, struct {
		Header, Package, Name, Embedded string
		Imports                         []proxyImport
		Methods                         []proxyMethod
	}{Header, pkg, name, embedded, imports, methods})
}

const stubTemplate = `{{.Header}}

package {{.Package}}

import (
{{- range .Imports}}
	{{.Alias}} {{q .Path}}
{{- end}}
)

// {{.Name}}Stub implements {{.Embedded}} with methods that perform nothing
// and return zero values. A replay embeds it in {{.Name}}Proxy, so a gated
// call released with a success outcome performs no real call.
type {{.Name}}Stub struct{}

var _ {{.Embedded}} = {{.Name}}Stub{}
{{range .Methods}}
func ({{$.Name}}Stub) {{.Name}}({{.ParamList}}) {{.ResultList}} {
{{- range .Results}}
	var {{.Name}} {{.Type}}
{{- end}}
{{- range .Params}}
	_ = {{.Name}}
{{- end}}
{{- if .Results}}
	return {{.ResultNames}}
{{- end}}
}
{{end}}`
