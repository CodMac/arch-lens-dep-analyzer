package helper

import (
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/jdk"
	jmetrics "github.com/CodMac/arch-lens-dep-analyzer/x/java/metrics"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/modelutil"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/resolve"
	jtypes "github.com/CodMac/arch-lens-dep-analyzer/x/java/types"
)

// 兼容出口：实现已按职责下沉到 types/modelutil/jdk/metrics/resolve 子包，
// 这里以包级变量转发，保持既有 helper.X 调用点不变。

// --- types：类型文本清洗 ---
var (
	IsPotentialClassName    = jtypes.IsPotentialClassName
	Contains                = jtypes.Contains
	ExtractParamType        = jtypes.ExtractParamType
	StripTypeUseAnnotations = jtypes.StripTypeUseAnnotations
	StripGenericArgs        = jtypes.StripGenericArgs
	Clean                   = jtypes.Clean
	NormalizeTypeWhitespace = jtypes.NormalizeTypeWhitespace
	NormalizeTypeText       = jtypes.NormalizeTypeText
	SplitArraySuffix        = jtypes.SplitArraySuffix
	CleanPreserveArray      = jtypes.CleanPreserveArray
	IsPrimitiveType         = jtypes.IsPrimitiveType
	IsBoxedPrimitive        = jtypes.IsBoxedPrimitive
	IsTypeVariable          = jtypes.IsTypeVariable
)

// --- modelutil：模型/包归属 ---
var (
	PackageNameOf       = modelutil.PackageNameOf
	PkgOf               = modelutil.PkgOf
	MethodParamsQN      = modelutil.MethodParamsQN
	ExtractMoresString  = modelutil.ExtractMoresString
	ExtractMoresStrings = modelutil.ExtractMoresStrings
	ExtractMoresBool    = modelutil.ExtractMoresBool
)

// --- jdk：标准库最小知识 ---
var KnownJdkReturnType = jdk.KnownJdkReturnType

// --- metrics：LOC/复杂度 ---
var (
	CalculateLOC        = jmetrics.CalculateLOC
	CalculateRawLOC     = jmetrics.CalculateRawLOC
	CalculateComplexity = jmetrics.CalculateComplexity
)

// --- resolve：类型/符号/继承解析 ---
var (
	IsScopeContainer           = resolve.IsScopeContainer
	PreciseResolve             = resolve.PreciseResolve
	PreciseResolveType         = resolve.PreciseResolveType
	ResolveTypeStrictScoped    = resolve.ResolveTypeStrictScoped
	ResolveTypeNameScoped      = resolve.ResolveTypeNameScoped
	ResolveTypeNameAt          = resolve.ResolveTypeNameAt
	ResolveInScope             = resolve.ResolveInScope
	ResolveInheritanceParent   = resolve.ResolveInheritanceParent
	IsTypeKind                 = resolve.IsTypeKind
	GetBestElement             = resolve.GetBestElement
	GetRealPackage             = resolve.GetRealPackage
	GetOwnerClassQN            = resolve.GetOwnerClassQN
	GetOwnerClassQNScoped      = resolve.GetOwnerClassQNScoped
	GetOwnerClass              = resolve.GetOwnerClass
	GetOwnerClassScoped        = resolve.GetOwnerClassScoped
	GetOutermostClassQN        = resolve.GetOutermostClassQN
	ExtractLocation            = resolve.ExtractLocation
	FindNamedChildOfType       = resolve.FindNamedChildOfType
	InheritanceSupertypes      = resolve.InheritanceSupertypes
	IsSubClassOf               = resolve.IsSubClassOf
	ResolveInheritedMemberType = resolve.ResolveInheritedMemberType
	IsUnknownDeclaredType      = resolve.IsUnknownDeclaredType
	StaticImportMemberQNs      = resolve.StaticImportMemberQNs
	ResolveTypeStrict          = resolve.ResolveTypeStrict
	ResolveAnnotationTarget    = resolve.ResolveAnnotationTarget
	IsDeclaredTypeParameter    = resolve.IsDeclaredTypeParameter
)
