package claims

import (
	"database/sql/driver"
	"encoding"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/fmind/go-claims/internal/model"
	"github.com/fmind/go-claims/internal/sanitize"
)

var (
	driverValuerType  = reflect.TypeFor[driver.Valuer]()
	sqlScannerType    = reflect.TypeFor[interface{ Scan(any) error }]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

func unwrapStructReflectType(t reflect.Type) (reflect.Type, error) {
	if t == nil {
		return nil, errors.New("entity type must be a Go struct or pointer to struct")
	}
	visited := make(map[reflect.Type]bool)
	for t.Kind() == reflect.Pointer {
		if visited[t] {
			return nil, fmt.Errorf("entity type %s is self-referential pointer", t.String())
		}
		visited[t] = true
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("entity type %s must be a struct or pointer to struct", t.String())
	}
	return t, nil
}

func parseJSONTag(tag string) (name string, skip, inline bool) {
	if tag == "-" {
		return "", true, false
	}
	if tag == "" {
		return "", false, false
	}
	parts := strings.Split(tag, ",")
	name = parts[0]
	for _, opt := range parts[1:] {
		if opt == "embed" || opt == "inline" {
			inline = true
		}
	}
	return name, false, inline
}

func isScalarStdStruct(t reflect.Type) (string, bool) {
	switch t.PkgPath() {
	case "time":
		if t.Name() == "Time" {
			return "datetime", true
		}
	case "net/url":
		if t.Name() == "URL" {
			return "url", true
		}
	case "net/netip":
		if t.Name() == "Addr" || t.Name() == "Prefix" {
			return "string", true
		}
	case "math/big":
		switch t.Name() {
		case "Int":
			return "bigint", true
		case "Float", "Rat":
			return "decimal", true
		}
	case "database/sql":
		if strings.HasPrefix(t.Name(), "Null") {
			return shortTypeName(t.Name()), true
		}
	}
	return "", false
}

func implementsScalarInterface(t reflect.Type) bool {
	if t == nil {
		return false
	}
	ptr := reflect.PointerTo(t)
	for _, iface := range []reflect.Type{driverValuerType, sqlScannerType, textMarshalerType} {
		if t.Implements(iface) || ptr.Implements(iface) {
			return true
		}
	}
	return false
}

func isScalarValueStruct(t reflect.Type) (string, bool) {
	if t == nil || t.Kind() != reflect.Struct {
		return "", false
	}
	if name, ok := isScalarStdStruct(t); ok {
		return name, true
	}
	if t.Name() == "" {
		return "", false
	}
	if implementsScalarInterface(t) {
		return shortTypeName(t.Name()), true
	}
	return "", false
}

// matchDirectStructRelation reports whether fieldType directly embeds or holds targetType
// (T, *T, []T, []*T, [N]T, or [N]*T) for pure Go struct composition relationships.
func matchDirectStructRelation(fieldType, targetType reflect.Type) (many, optional, ok bool) {
	if fieldType == nil || targetType == nil {
		return false, false, false
	}
	switch fieldType.Kind() {
	case reflect.Struct:
		return false, false, fieldType == targetType
	case reflect.Pointer:
		return false, true, fieldType.Elem() == targetType
	case reflect.Slice, reflect.Array:
		elem := fieldType.Elem()
		if elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		return true, false, elem == targetType
	default:
		return false, false, false
	}
}

func formatMermaidScalarType(ft reflect.Type, visited map[reflect.Type]bool) (typeName string, nullable bool) {
	if visited == nil {
		visited = make(map[reflect.Type]bool)
	}
	if visited[ft] {
		if ft.Name() != "" {
			return sanitize.MermaidID(shortTypeName(ft.Name())), false
		}
		return "any", false
	}
	visited[ft] = true
	defer delete(visited, ft)

	if ft.Kind() == reflect.Pointer {
		nullable = true
		ft = ft.Elem()
		if visited[ft] {
			if ft.Name() != "" {
				return sanitize.MermaidID(shortTypeName(ft.Name())), nullable
			}
			return "any", nullable
		}
		visited[ft] = true
		defer delete(visited, ft)
	}
	if ft.PkgPath() == "database/sql" {
		if inner, ok := unwrapNullableWrapperType(ft); ok {
			innerType, _ := formatMermaidScalarType(inner, visited)
			return innerType, true
		}
	}
	if name, ok := isScalarValueStruct(ft); ok {
		return sanitize.MermaidID(name), nullable
	}
	// Preserve named non-struct scalar types that implement TextMarshaler/Scanner/Valuer (such as uuid.UUID [16]byte).
	if ft.Name() != "" && (ft.Kind() == reflect.Array || ft.Kind() == reflect.Slice) && implementsScalarInterface(ft) {
		return sanitize.MermaidID(shortTypeName(ft.Name())), nullable
	}
	switch ft.Kind() {
	case reflect.Bool:
		return "bool", nullable
	case reflect.String:
		return "string", nullable
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "int", nullable
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return "uint", nullable
	case reflect.Float32, reflect.Float64:
		return "float", nullable
	case reflect.Slice, reflect.Array:
		if ft.Elem().Kind() == reflect.Uint8 {
			return "bytes", nullable
		}
		elemType, _ := formatMermaidScalarType(ft.Elem(), visited)
		return elemType + "[]", nullable
	case reflect.Map:
		return "map", nullable
	default:
		if ft.Name() != "" {
			return sanitize.MermaidID(shortTypeName(ft.Name())), nullable
		}
		return "any", nullable
	}
}

type flattenedField struct {
	goName      string
	displayName string
	fieldType   reflect.Type
}

type structFieldInfo struct {
	displayName string
	fieldType   reflect.Type
}

func embeddedStructTarget(f reflect.StructField, jsonName string, inline bool) (reflect.Type, bool) {
	shouldFlatten := inline || (f.Anonymous && jsonName == "")
	if !shouldFlatten {
		return nil, false
	}
	ft := f.Type
	if ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	if ft.Kind() != reflect.Struct {
		return nil, false
	}
	if _, scalar := isScalarValueStruct(ft); scalar {
		return nil, false
	}
	return ft, true
}

func flattenStructFields(root reflect.Type) []flattenedField {
	visitedTypes := map[reflect.Type]bool{root: true}
	seenDisplay := make(map[string]bool)
	seenGoName := make(map[string]bool)
	var out []flattenedField

	// Breadth-first expansion mirrors Go and encoding/json/v2 field shadowing rules.
	currentLevel := []reflect.Type{root}
	for len(currentLevel) > 0 {
		var nextLevel []reflect.Type
		for _, typ := range currentLevel {
			for f := range typ.Fields() {
				jsonName, skip, inline := parseJSONTag(f.Tag.Get("json"))
				if skip {
					continue
				}
				if !f.IsExported() {
					if f.Anonymous && jsonName == "" {
						if embType, ok := embeddedStructTarget(f, "", false); ok && !visitedTypes[embType] {
							visitedTypes[embType] = true
							nextLevel = append(nextLevel, embType)
						}
					}
					continue
				}
				if embType, ok := embeddedStructTarget(f, jsonName, inline); ok {
					if !visitedTypes[embType] {
						visitedTypes[embType] = true
						nextLevel = append(nextLevel, embType)
					}
					continue
				}
				if f.Type.Kind() == reflect.Func || f.Type.Kind() == reflect.Chan {
					continue
				}
				displayName := f.Name
				if jsonName != "" {
					displayName = jsonName
				}
				if seenDisplay[displayName] || seenGoName[f.Name] {
					continue
				}
				seenDisplay[displayName] = true
				seenGoName[f.Name] = true
				out = append(out, flattenedField{
					goName:      f.Name,
					displayName: displayName,
					fieldType:   f.Type,
				})
			}
		}
		currentLevel = nextLevel
	}
	return out
}

func collectStructFieldMap(t reflect.Type) map[string]structFieldInfo {
	flat := flattenStructFields(t)
	out := make(map[string]structFieldInfo, len(flat)*2)
	for _, f := range flat {
		info := structFieldInfo{displayName: f.displayName, fieldType: f.fieldType}
		out[f.goName] = info
		out[f.displayName] = info
	}
	return out
}

// unwrapNullableWrapperType unwraps nullable scalar wrappers (such as database/sql.Null[T],
// database/sql.NullString, or a 2-field {Value T, Valid bool} scalar implementing sql.Scanner)
// to their underlying scalar type so nullable foreign keys match non-null primary keys.
func unwrapNullableWrapperType(t reflect.Type) (reflect.Type, bool) {
	if t == nil || t.Kind() != reflect.Struct {
		return nil, false
	}
	if _, scalar := isScalarValueStruct(t); !scalar {
		return nil, false
	}
	if t.NumField() != 2 {
		return nil, false
	}
	var validFound bool
	var valueType reflect.Type
	for f := range t.Fields() {
		if !f.IsExported() {
			return nil, false
		}
		if f.Name == "Valid" && f.Type.Kind() == reflect.Bool {
			validFound = true
			continue
		}
		valueType = f.Type
	}
	if validFound && valueType != nil {
		return valueType, true
	}
	return nil, false
}

func unwrapFKBaseType(t reflect.Type, allowSlice bool) (base reflect.Type, isMany bool) {
	visited := make(map[reflect.Type]bool)
	for t != nil && !visited[t] {
		visited[t] = true
		switch t.Kind() {
		case reflect.Pointer:
			t = t.Elem()
		case reflect.Slice, reflect.Array:
			if !allowSlice || t.Elem().Kind() == reflect.Uint8 {
				return t, isMany
			}
			isMany = true
			t = t.Elem()
		case reflect.Struct:
			if inner, ok := unwrapNullableWrapperType(t); ok {
				t = inner
				continue
			}
			return t, isMany
		default:
			return t, isMany
		}
	}
	return t, isMany
}

// shortTypeName strips module/package path prefixes from simple generic type names
// such as "Box[example.com/pkg.Item]" -> "Box[pkg.Item]".
func shortTypeName(rawName string) string {
	open := strings.IndexByte(rawName, '[')
	if open < 0 || !strings.HasSuffix(rawName, "]") {
		return rawName
	}
	rawArgs := rawName[open+1 : len(rawName)-1]
	parts := strings.Split(rawArgs, ",")
	for i, p := range parts {
		s := strings.TrimSpace(p)
		if !strings.ContainsAny(s, " ()") {
			if dot := strings.LastIndexByte(s, '.'); dot > 0 {
				if _, after, ok := strings.CutLast(s[:dot], "/"); ok {
					s = after + s[dot:]
				}
			}
		}
		parts[i] = s
	}
	return rawName[:open] + "[" + strings.Join(parts, ", ") + "]"
}

type entityExtractError struct {
	err    error
	misuse bool
}

func extractEntityFactFromType(t reflect.Type, name, description string, fields []string, relationships []Relationship) (model.EntityFact, map[string]structFieldInfo, map[string]int, []EntityConstraint, *entityExtractError) {
	entityName := strings.TrimSpace(name)
	if entityName == "" {
		entityName = shortTypeName(t.Name())
	}
	if entityName == "" {
		return model.EntityFact{}, nil, nil, nil, &entityExtractError{err: errors.New("anonymous struct requires Entity.Name"), misuse: true}
	}

	if len(fields) == 0 {
		return model.EntityFact{}, nil, nil, nil, &entityExtractError{
			err:    fmt.Errorf("Entity.Fields is required for struct %s (explicitly list the domain attributes to project)", entityName),
			misuse: true,
		}
	}
	if len(fields) > sanitize.MaxEntityAttributes {
		return model.EntityFact{}, nil, nil, nil, &entityExtractError{
			err:    fmt.Errorf("struct %s projects %d fields, exceeding limit %d", entityName, len(fields), sanitize.MaxEntityAttributes),
			misuse: true,
		}
	}

	flat := flattenStructFields(t)
	aliases := make(map[string]structFieldInfo, len(flat)*2)
	for _, f := range flat {
		info := structFieldInfo{displayName: f.displayName, fieldType: f.fieldType}
		aliases[f.goName] = info
		aliases[f.displayName] = info
	}

	attrs := make([]model.EntityAttribute, 0, len(fields))
	attrIndex := make(map[string]int, len(fields))
	for _, rawField := range fields {
		clean := strings.TrimSpace(rawField)
		if clean == "" {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{
				err:    fmt.Errorf("Entity.Fields for struct %s contains blank field name", entityName),
				misuse: true,
			}
		}
		info, ok := aliases[clean]
		if !ok {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{
				err:    fmt.Errorf("projected field %q not found on struct %s", clean, entityName),
				misuse: true,
			}
		}
		if _, dup := attrIndex[info.displayName]; dup {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{
				err:    fmt.Errorf("duplicate projected field %q in Entity.Fields on struct %s", clean, entityName),
				misuse: true,
			}
		}
		typeName, nullable := formatMermaidScalarType(info.fieldType, nil)
		attrIndex[info.displayName] = len(attrs)
		attrs = append(attrs, model.EntityAttribute{
			Name:     info.displayName,
			Nullable: nullable,
			Type:     typeName,
		})
	}

	var rels []model.EntityRelationship
	var relConstraints []EntityConstraint
	for _, rel := range relationships {
		if rel.target == nil {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{
				err:    fmt.Errorf("relationship %q missing target type; construct with claims.Rel[TargetStruct](claims.Relationship{...})", rel.Field),
				misuse: true,
			}
		}
		srcInfo, ok := aliases[strings.TrimSpace(rel.Field)]
		if !ok {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{err: fmt.Errorf("relationship attribute %q not found on struct %s", rel.Field, entityName)}
		}
		targetType, err := unwrapStructReflectType(rel.target)
		if err != nil {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{err: fmt.Errorf("relationship %q target: %w", rel.Field, err), misuse: true}
		}
		targetName := strings.TrimSpace(rel.TargetName)
		if targetName == "" {
			targetName = shortTypeName(targetType.Name())
		}
		if targetName == "" {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{err: fmt.Errorf("relationship %q target requires named struct or TargetName", rel.Field), misuse: true}
		}
		label := strings.TrimSpace(rel.Label)
		if label == "" {
			label = srcInfo.displayName
		}

		targetField := strings.TrimSpace(rel.TargetField)
		if targetField == "" {
			// Pure Go struct composition relationship (field holds Target, *Target, []Target, etc.).
			compMany, compOpt, matches := matchDirectStructRelation(srcInfo.fieldType, targetType)
			if !matches {
				return model.EntityFact{}, nil, nil, nil, &entityExtractError{
					err: fmt.Errorf("relationship %s.%s (%s) does not directly hold %s (set TargetField for scalar foreign-key references)",
						entityName, srcInfo.displayName, srcInfo.fieldType, targetName),
					misuse: true,
				}
			}
			rels = append(rels, model.EntityRelationship{
				From:        entityName,
				FromField:   srcInfo.displayName,
				Label:       label,
				Many:        rel.Many || compMany,
				Optional:    rel.Optional || compOpt,
				To:          targetName,
				ToNamespace: targetType.PkgPath(),
			})
			if !rel.Rule.isZero() {
				var fields []string
				if _, projected := attrIndex[srcInfo.displayName]; projected {
					fields = []string{srcInfo.displayName}
				}
				relConstraints = append(relConstraints, EntityConstraint{
					Fields: fields,
					Rule:   rel.Rule,
				})
			}
			continue
		}

		// Scalar reference / foreign-key relationship verified against TargetField on targetType.
		attrIdx, projected := attrIndex[srcInfo.displayName]
		if !projected {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{
				err:    fmt.Errorf("relationship field %q on struct %s must be listed in Entity.Fields", rel.Field, entityName),
				misuse: true,
			}
		}
		targetMap := collectStructFieldMap(targetType)
		dstInfo, ok := targetMap[targetField]
		if !ok {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{err: fmt.Errorf("relationship target attribute %q not found on struct %s", targetField, targetName)}
		}
		srcBase, srcMany := unwrapFKBaseType(srcInfo.fieldType, true)
		dstBase, _ := unwrapFKBaseType(dstInfo.fieldType, false)
		if srcBase != dstBase {
			return model.EntityFact{}, nil, nil, nil, &entityExtractError{err: fmt.Errorf("relationship %s.%s (%s) is incompatible with %s.%s (%s)",
				entityName, srcInfo.displayName, srcBase, targetName, dstInfo.displayName, dstBase)}
		}
		optional := rel.Optional || attrs[attrIdx].Nullable
		hasRejectRule := !rel.Rule.isZero() && rel.Rule.kind == model.RuleKindReject
		rels = append(rels, model.EntityRelationship{
			ForeignKey:  hasRejectRule,
			From:        entityName,
			FromField:   srcInfo.displayName,
			Label:       label,
			Many:        rel.Many || srcMany,
			Optional:    optional,
			TargetField: dstInfo.displayName,
			To:          targetName,
			ToNamespace: targetType.PkgPath(),
		})
		if !rel.Rule.isZero() {
			keyBadge := EntityKey("")
			if hasRejectRule {
				keyBadge = EntityKey(model.KeyFK)
			}
			relConstraints = append(relConstraints, EntityConstraint{
				Fields: []string{srcInfo.displayName},
				Key:    keyBadge,
				Rule:   rel.Rule,
			})
		}
	}
	if len(rels) > sanitize.MaxEntityRelationships {
		return model.EntityFact{}, nil, nil, nil, &entityExtractError{
			err: fmt.Errorf("struct %s has %d relationships, exceeding limit %d", entityName, len(rels), sanitize.MaxEntityRelationships),
		}
	}

	return model.EntityFact{
		Attributes:    attrs,
		Description:   strings.TrimSpace(description),
		Name:          entityName,
		Namespace:     t.PkgPath(),
		Relationships: rels,
	}, aliases, attrIndex, relConstraints, nil
}
