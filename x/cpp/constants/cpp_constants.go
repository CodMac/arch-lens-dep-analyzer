// Package constants 集中定义 C/C++ 语言的 Mores key 常量，避免业务代码散落魔法字符串。
package constants

// =============================================================================
// C/C++ Collector 采集的 Element.Extra.Mores
// =============================================================================

const (
	// FunctionReturnType 函数/方法的返回类型基类型文本（取自声明 type 字段，
	// 不含声明器中的 * / & / 数组；如 `Operated& operator+=` 记为 "Operated"）-> string
	FunctionReturnType = "cpp.function.return_type"
	// FunctionReturnDeclType 函数/方法的完整返回类型（含声明器中的 * / & / const，
	// 如 `Operated& operator+=` 记为 "Operated&"、`const char* f()` 记为 "const char*"）-> string
	FunctionReturnDeclType = "cpp.function.return_decl_type"
	// FunctionReturnTypeWithQN 函数/方法的返回类型 QN -> string
	FunctionReturnTypeWithQN = "cpp.function.return_type_with_qn"
	// FunctionParameters 函数/方法的参数列表 (原始类型文本 + 名称) -> []string
	FunctionParameters = "cpp.function.parameters"
	// FunctionParametersWithQN 函数/方法的参数列表 (类型 QN + 名称) -> []string
	FunctionParametersWithQN = "cpp.function.parameters_with_qn"
	// FunctionIsDeclaration 是否为函数声明（无函数体）-> bool
	FunctionIsDeclaration = "cpp.function.is_declaration"
	// FunctionIsVariadic 是否为可变参数函数 (... ) -> bool
	FunctionIsVariadic = "cpp.function.is_variadic"
	// FunctionIsOperator 是否为运算符重载 -> bool
	FunctionIsOperator = "cpp.function.is_operator"
	// FunctionIsConstructor 是否为构造函数 -> bool
	FunctionIsConstructor = "cpp.function.is_constructor"
	// FunctionIsDestructor 是否为析构函数 -> bool
	FunctionIsDestructor = "cpp.function.is_destructor"
	// FunctionIsVirtual 是否为虚函数 -> bool
	FunctionIsVirtual = "cpp.function.is_virtual"
	// FunctionIsOverride 是否声明为 override（隐含虚函数）-> bool
	FunctionIsOverride = "cpp.function.is_override"
	// FunctionIsFinal 是否声明为 final（禁止进一步覆盖）-> bool
	FunctionIsFinal = "cpp.function.is_final"
	// FunctionIsPureVirtual 是否为纯虚函数 -> bool
	FunctionIsPureVirtual = "cpp.function.is_pure_virtual"
	// FunctionIsExplicit 是否为 explicit 转换构造/转换运算符 -> bool
	FunctionIsExplicit = "cpp.function.is_explicit"
	// FunctionIsNoexcept 是否声明为 noexcept -> bool
	FunctionIsNoexcept = "cpp.function.is_noexcept"
	// FunctionIsDefaulted 是否为 `= default`（编译器默认生成）-> bool
	FunctionIsDefaulted = "cpp.function.is_defaulted"
	// FunctionIsDeleted 是否为 `= delete`（显式删除）-> bool
	FunctionIsDeleted = "cpp.function.is_deleted"

	// VariableRawType 局部变量/全局变量的基类型文本（保留模板实参，剥离 cv/指针/引用/数组）-> string
	VariableRawType = "cpp.variable.raw_type"
	// VariableDeclType 局部变量/全局变量的完整声明类型（含 cv/指针/引用/数组/函数指针）-> string
	VariableDeclType = "cpp.variable.decl_type"
	// VariableTypeWithQN 局部变量/全局变量的类型 QN -> string
	VariableTypeWithQN = "cpp.variable.type_with_qn"
	// VariableIsStatic 变量是否为 static 存储类 -> bool
	VariableIsStatic = "cpp.variable.is_static"
	// VariableIsExtern 变量是否为 extern 存储类 -> bool
	VariableIsExtern = "cpp.variable.is_extern"
	// VariableIsConst 变量是否为 const -> bool
	VariableIsConst = "cpp.variable.is_const"
	// VariableIsConstexpr 变量是否为 constexpr -> bool
	VariableIsConstexpr = "cpp.variable.is_constexpr"
	// VariableIsThreadLocal 变量是否为 thread_local 存储类 -> bool
	VariableIsThreadLocal = "cpp.variable.is_thread_local"
	// VariableAlignas 变量的 alignas 对齐值表达式原文（如 "16"）-> string
	VariableAlignas = "cpp.variable.alignas"
	// VariableIsGlobal 变量是否为全局变量（顶层声明）-> bool
	VariableIsGlobal = "cpp.variable.is_global"
	// VariableLambdaQN 变量初始化为 lambda 时，对应 Lambda 元素的 QN -> string
	VariableLambdaQN = "cpp.variable.lambda_qn"

	// FieldRawType 成员字段的基类型文本（保留模板实参，剥离 cv/指针/引用/数组）-> string
	FieldRawType = "cpp.field.raw_type"
	// FieldDeclType 成员字段的完整声明类型（含 cv/指针/引用/数组/函数指针）-> string
	FieldDeclType = "cpp.field.decl_type"
	// FieldTypeWithQN 成员字段的类型 QN -> string
	FieldTypeWithQN = "cpp.field.type_with_qn"
	// FieldIsStatic 字段是否为 static -> bool
	FieldIsStatic = "cpp.field.is_static"
	// FieldIsConst 字段是否为 const -> bool
	FieldIsConst = "cpp.field.is_const"
	// FieldIsFunctionPointer 字段是否为函数指针类型 -> bool
	FieldIsFunctionPointer = "cpp.field.is_function_pointer"
	// FieldSignature 函数指针字段的签名（返回类型 + 参数类型，如 "void*(size_t)"）-> string
	FieldSignature = "cpp.field.signature"
	// FieldTypeAlias 字段源码类型别名（typedef 名，如 cJSON_bool）；与展开后的
	// type_with_qn 并存，供展示层保留源码拼写 -> string
	FieldTypeAlias = "cpp.field.type_alias"
	// FieldLambdaQN 字段初始化为 lambda 时，对应 Lambda 元素的 QN -> string
	FieldLambdaQN = "cpp.field.lambda_qn"

	// LambdaCaptureDefault 默认捕获方式（[=] -> "value"，[&] -> "reference"）-> string
	LambdaCaptureDefault = "cpp.lambda.capture_default"
	// LambdaCaptures 捕获列表原文（按逗号分隔，如 ["outer"] / ["&outer"] / ["="]）-> []string
	LambdaCaptures = "cpp.lambda.captures"
	// LambdaIsMutable 是否为 mutable lambda -> bool
	LambdaIsMutable = "cpp.lambda.is_mutable"
	// LambdaIsGeneric 是否为泛型 lambda（形参含 auto）-> bool
	LambdaIsGeneric = "cpp.lambda.is_generic"
	// LambdaIsVariadic 是否为可变参数 lambda（形参含 ...）-> bool
	LambdaIsVariadic = "cpp.lambda.is_variadic"

	// StructIsUnion 是否为 union -> bool
	StructIsUnion = "cpp.struct.is_union"
	// StructIsDeclaration 是否为前向声明 (struct Foo;) -> bool
	StructIsDeclaration = "cpp.struct.is_declaration"

	// ClassSuperClass C++ 类的基类名列表（不含继承方式，供依赖解析）-> []string
	ClassSuperClass = "cpp.class.superclass"
	// ClassBaseSpec 基类声明原文列表（含继承方式，如 "virtual public BaseA" / "private BaseB"）-> []string
	ClassBaseSpec = "cpp.class.base_specs"
	// ClassIsFinal 类声明是否带 final（struct D final : B）-> bool
	ClassIsFinal = "cpp.class.is_final"
	// ClassIsDeclaration 是否为类的前向声明 -> bool
	ClassIsDeclaration = "cpp.class.is_declaration"
	// ClassFriendTypes 友元类型声明（friend class X;）的类型文本列表 -> []string
	ClassFriendTypes = "cpp.class.friend_types"
	// ClassFriendFunctions 友元函数声明（friend void f(int);）的 "名(签名)" 列表 -> []string
	ClassFriendFunctions = "cpp.class.friend_functions"

	// EnumIsScoped 是否为 C++ enum class -> bool
	EnumIsScoped = "cpp.enum.is_scoped"
	// EnumIsDeclaration 是否为枚举前向声明 (enum E : int;) -> bool
	EnumIsDeclaration = "cpp.enum.is_declaration"
	// EnumUnderlying 枚举底层类型文本 (enum E : unsigned char -> "unsigned char") -> string
	EnumUnderlying = "cpp.enum.underlying"
	// EnumConstantValue 枚举常量显式值表达式原文 (MIN = 0 -> "0") -> string
	EnumConstantValue = "cpp.enum_constant.value"

	// TypeUnderlying typedef/using 别名指向的底层类型文本 -> string
	TypeUnderlying = "cpp.type.underlying"
	// TypeUnderlyingWithQN typedef/using 底层类型绑定后的 QN -> string
	TypeUnderlyingWithQN = "cpp.type.underlying_with_qn"
	// TypeIsConcept 是否为 C++20 concept（underlying 是约束表达式而非类型，不参与别名展开）-> bool
	TypeIsConcept = "cpp.type.is_concept"

	// MacroName 宏名 -> string
	MacroName = "cpp.macro.name"
	// MacroBody 宏体原文 -> string
	MacroBody = "cpp.macro.body"
	// MacroIsFunctionLike 是否为函数式宏 #define F(x) -> bool
	MacroIsFunctionLike = "cpp.macro.is_function_like"
	// MacroParameters 函数式宏的形参名列表（不含 ...）-> []string
	MacroParameters = "cpp.macro.parameters"
	// MacroIsVariadic 是否为可变参数宏 #define F(fmt, ...) -> bool
	MacroIsVariadic = "cpp.macro.is_variadic"

	// NamespaceName 元素所属最近外层 namespace 全 QN（全局/顶层为空）-> string
	// 与展示层 NamespaceQN 同源；不是直接父容器（类/函数内的成员取其所在 namespace）。
	NamespaceName = "cpp.namespace"
	// TemplateParams 模板参数声明原文 -> string
	TemplateParams = "cpp.template.params"
	// TemplateArgs 模板实参列表（类型/函数特化或变量实例化）-> []string
	TemplateArgs = "cpp.template.args"
	// TemplateIsSpecialization 是否为显式/偏特化 -> bool
	TemplateIsSpecialization = "cpp.template.is_specialization"
	// TemplateSpecializations 主模板元素上记录其全部特化声明原文
	// （如 ["Box<int>", "Box<T*>"]）-> []string
	TemplateSpecializations = "cpp.template.specializations"
	// TemplateSpecializationArgs 特化成员所属特化的模板实参
	// （如 Box<int> 的成员记 ["int"]、Box<T*> 记 ["T*"]）-> []string
	TemplateSpecializationArgs = "cpp.template.specialization_args"
	// Condition 元素所在条件编译分支（如 #ifdef X / #ifndef Y / #else / #elif Z）-> string
	Condition = "cpp.condition"
	// Visibility 成员可见性 (public/private/protected) -> string
	Visibility = "cpp.visibility"
	// IsDeclaration 通用声明标记（前向声明/extern 声明）-> bool
	IsDeclaration = "cpp.is_declaration"

	// BlockKind 作用域块种类：if/for/while/do/switch/case/else/try/catch/compound；
	// 函数体不单独建 SCOPE_BLOCK，由 FUNCTION/METHOD 元素以 function_body 表示 -> string
	BlockKind = "cpp.block.kind"
	// BlockIsFunctionBody 该元素是否代表函数体作用域（FUNCTION/METHOD 元素为 true）-> bool
	BlockIsFunctionBody = "cpp.block.is_function_body"
	// MethodIsFunctionPointerSlot 方法元素是否为函数指针字段的可调用槽
	// （与同名字段成对出现，供 CALL 目标使用）-> bool
	MethodIsFunctionPointerSlot = "cpp.method.is_function_pointer_slot"

	// NamespaceIsInline inline namespace（C++11）-> bool
	NamespaceIsInline = "cpp.namespace.is_inline"
	// Linkage 元素所在链接规范（extern "C" -> "C"）-> string
	Linkage = "cpp.linkage"
	// ModuleName 文件所属 C++20 模块名（`export module foo;`）-> string
	ModuleName = "cpp.module.name"
	// ModuleIsExport 模块声明是否带 export -> bool
	ModuleIsExport = "cpp.module.is_export"
	// ModuleHasGlobalFragment 文件是否含全局模块片段（module;）-> bool
	ModuleHasGlobalFragment = "cpp.module.has_global_fragment"
	// ModuleHasPrivateFragment 文件是否含私有模块片段（module :private;）-> bool
	ModuleHasPrivateFragment = "cpp.module.has_private_fragment"

	// FileLOC 文件有效行数 -> int
	FileLOC = "cpp.file.metrics.loc"
	// FileRawLOC 文件行数 -> int
	FileRawLOC = "cpp.file.metrics.loc_raw"
)

// =============================================================================
// 关系 (Rel) Mores key
// =============================================================================

const (
	// RelRawText 关系原始文本（如 include 路径、函数调用文本）-> string
	RelRawText = "cpp.rel.raw_text"
	// RelAstKind 触发关系的 AST 节点类型 -> string
	RelAstKind = "cpp.rel.ast_kind"
	// RelCallIsIndirect 是否为经函数指针的间接调用（CALL 目标为方法槽）-> bool
	RelCallIsIndirect = "cpp.call.is_indirect"
	// RelAssignOperator 赋值运算符 -> string
	RelAssignOperator = "cpp.rel.assign.operator"
	// RelAssignIsInitializer 是否为变量初始化 -> bool
	RelAssignIsInitializer = "cpp.rel.assign.is_initializer"
	// RelIncludeIsSystem 是否为系统/三方头文件 (#include <...>) -> bool
	RelIncludeIsSystem = "cpp.rel.include.is_system"
	// RelImplLinkSignature ImplLink 配对签名 -> string
	RelImplLinkSignature = "cpp.rel.impl_link.signature"
	// RelImportIsModule 是否为 C++20 模块导入（import foo; / import <x>;）-> bool
	RelImportIsModule = "cpp.rel.import.is_module"
	// RelImportIsExport 是否为再导出导入（export import foo;）-> bool
	RelImportIsExport = "cpp.rel.import.is_export"
)

// =============================================================================
// ImportInfo.Attrs 语言专属键
// =============================================================================

const (
	// ImportAttrIsSystem 是否为系统/三方头文件 (#include <...> / import <...>) -> bool
	ImportAttrIsSystem = "cpp.include.is_system"
	// ImportAttrIsModule 是否为 C++20 模块导入（import foo;）-> bool
	ImportAttrIsModule = "cpp.import.is_module"
	// ImportAttrIsExport 是否为再导出导入（export import foo;）-> bool
	ImportAttrIsExport = "cpp.import.is_export"
)
