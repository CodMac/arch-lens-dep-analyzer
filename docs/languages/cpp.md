# C/C++ 语言实现边界

> 适用范围：`x/cpp/` · 与 [qn-format.md](../qn-format.md)（QN 契约）、[language-extension.md](../language-extension.md)（SPI 契约）互为补充
>
> 本文档回答「C/C++ 支持到什么程度」：元素/关系覆盖清单、声明-实现配对模型、条件编译策略、**统一口径**、**能力边界总表**与**路标规划**。
> 行为契约由 `x/cpp/testdata/e2e/baseline.golden.jsonl`（LevelBalanced；行数/元素/关系计数以该快照为准）锚定。
>
> 本文档是后续优化的**基线与方向参考**：§7.1 固定语义口径，§7.2 是唯一的 Gap 清单（按影响排优先级），§7.3 是路标。修改实现后须同步本文件与 golden。

## 1. 总体状态

C 与 C++ **共用同一套实现**（`x/cpp/`），仅 Parser 层按扩展名选 grammar。全部 9 个 SPI（Parser / ParserFactory / Collector / Binder / Extractor / Linker / NoiseFilter / SymbolResolver / SymbolBuilder）已实现并经 `x/cpp/init.go` 同时注册为 `core.LangC` 与 `core.LangCPP`。

### 1.1 grammar 选型

`tree-sitter-cpp` 是 `tree-sitter-c` 的**严格超集**（C 独有规则为空集），因此：

| 扩展名 | grammar | 说明 |
|---|---|---|
| `.c` | tree-sitter-c | 纯 C 优先，AST 与 cpp grammar 对纯 C 代码逐节点一致 |
| `.h` | tree-sitter-cpp | 超集，兼容纯 C 头文件与 C++ 头文件 |
| `.cpp` / `.hpp` / `.cc` / `.cxx` | tree-sitter-cpp | C++ |
| 其它 | tree-sitter-cpp | 兜底 |

> CLI 侧 `-lang c` 扫描 `.c`/`.h`，`-lang cpp` 扫描 `.cpp`/`.hpp`/`.cc`/`.cxx`/`.h`（见 `cmd/analyzer/main.go` 的 `langExtensions`）。

### 1.2 处理流水线

| 阶段 | 入口 | 职责 | 详见 |
|---|---|---|---|
| Parser | `x/cpp/cpp_parser.go` + `x/cpp/preproc` | 条件编译双树（投影树 + 原始树）、宏归一化（等长置空）、分支回补、死区标注 | §5 |
| Collector | `x/cpp/collector` | Step 0–6：文件元素 → include/模块导入 → 递归定义（QN 分配 / 匿名承载 / 条件标注 / 控制流声明作用域 / friend）→ 原始树补元素 → 分支回补 → 元素元数据增强（`x/cpp/enricher/ele`）→ namespace 汇总 → 展示字段 → 动作树根；注册前经 `core.PostCollectNormalizer` 做跨文件 Kind 归正（namespace 限定自由函数） | §2、§5.2–5.3 |
| Binder | `x/cpp/binder` | raw 类型文本 → QN；typedef/using 别名链按 owner 作用域/文件优先递归展开；多词基本类型归一化 | §6.3 |
| Extractor | `x/cpp/extractor` | 结构关系 + 动作关系 + 派生关系（`extractor/derived`）；关系元数据由 `x/cpp/enricher/rel` 填充；多树按字节区间去重 | §3、§5.5 |
| Linker | `x/cpp/linker` | Contain 拓扑 + ImplLink 签名配对 + OVERRIDE | §4 |
| SymbolResolver | `x/cpp/symbol_resolver` | 两段式：归一化为 `expr` → 作用域链/继承链查找 + 链式类型传播；承载类型文本解析、签名归一、基类解析与符号查找 | §6.2 |
| NoiseFilter | `x/cpp/noise_filter` | 复用 `core.DefaultNoiseFilter` 三态；ImplLink 恒保留 | §8 |

### 1.3 实现包结构

C/C++ 支持按「纯语法 / 元数据增强 / 横向解析 / 阶段实现」分层，避免单文件膨胀：

| 包 | 职责 |
|---|---|
| `x/cpp/declarator` | 纯语法声明器链模型：指针/引用/数组/函数指针/嵌套括号/限定名、参数与返回类型文本归一化。不依赖 `FileContext`，供 collector/binder/extractor/linker 共用 |
| `x/cpp/enricher/ele` | 元素元数据富化：按 `ElementKind` 分文件填充 `Mores`（函数/变量/字段/类型/Lambda/存储/展示字段） |
| `x/cpp/enricher/rel` | 关系元数据富化：Extractor 只产关系骨架，这里按 `DependencyType` 写 `raw_text`/`ast_kind` 与类型专有键，并清理临时字段 |
| `x/cpp/symbol_resolver` | 横向解析服务：类型文本→QN、别名展开、动作表达式归一化、作用域/类型链查找、重载选择、签名归一、基类解析 |
| `x/cpp/collector` | 门面 + 同包分文件：`collect`（编排）/`includes`（include 与模块）/`basic`（递归定义）/`identify`（元素识别）/`qn`（QN 计算）/`conditional`（条件编译栈）/`scopes`（控制流作用域）/`spanned`（分支回补）/`template_meta` |
| `x/cpp/extractor` | 门面 + 同包分文件：`hierarchy`（结构层级）/`structural`（结构关系）/`actions*`（动作关系，按调用/新建转型/赋值初始化/using/use 细分）/`derived`（CAPTURE 推导） |

## 2. 元素覆盖（CodeElement）

| 元素 | QN 格式 | 说明 |
|---|---|---|
| File | `相对路径`（正斜杠） | 头文件与源文件各自是独立 File 元素 |
| Namespace | `ns1` / `ns1::ns2` | 嵌套 namespace 逐级拆分，每级独立元素；匿名 namespace 记 `$anon`；**可重开**，同文件同名重开归一为同一 QN（不参与 `$N`） |
| Struct / Class | `ns::类型名` | `struct`/`union` 均产 STRUCT（union 记 `cpp.struct.is_union`）；类内嵌套类型 `Outer::Inner`；前向声明（含 `template <typename T> class Foo;`）保留为元素并记 `cpp.class.is_declaration=true` |
| Enum / EnumConstant | `ns::枚举名` / `ns::枚举名::常量` | `enum class` 记 `cpp.enum.is_scoped=true`；前向声明（`enum E : int;`）记 `cpp.enum.is_declaration=true`；底层类型记 `cpp.enum.underlying`（如 `"unsigned char"`）；常量显式值表达式原文记 `cpp.enum_constant.value`（如 `"1 << 0"`、`"F_READ \| F_WRITE"`） |
| Function（定义） | `[ns::]函数名(参数类型列表)` | 有函数体 |
| FunctionDecl（声明） | 同上 | 头文件原型 / 无函数体 declaration |
| Method（定义） | `ns::类名::方法名(参数类型列表)` | 类内定义或类外 `ns::Class::method` 定义 |
| MethodDecl（声明） | 同上 | 类内成员声明 |
| Field | `类QN::字段名` | 含 static / const 字段 |
| Type（typedef / using / concept） | `[ns::]别名` | typedef/using 的底层类型记 `cpp.type.underlying`；与同名 struct tag 以同 QN 不同 Kind 共存。C++20 `concept X = 约束;` 同样归 Type，`cpp.type.underlying` 记约束表达式原文，`cpp.is_declaration=false` + `cpp.type.is_concept=true`（不参与别名展开） |
| Variable | `所在作用域QN::变量名` | 局部变量挂函数/块/Lambda；全局变量挂文件（`cpp.variable.is_global=true`）；控制流语句头部的声明挂语句体块（§2.2.1）。类型：`raw_type` 基类型 + `decl_type` 完整声明类型（E6） |
| Macro | `宏名` | `#define`；函数式宏记 `cpp.macro.is_function_like=true`，宏体原文入 `cpp.macro.body`，形参名入 `cpp.macro.parameters`，可变参数记 `cpp.macro.is_variadic=true` |
| Lambda | `容器QN::lambda$N` | 形参/局部变量挂其下 |
| ScopeBlock | `容器QN::block$N` | 非函数体/Lambda 体的 `compound_statement`（if/for/switch/catch 体等）；控制流语句头部的声明挂对应语句体块（§2.2.1） |

### 2.1 参数签名规则

参数类型列表是 QN 的一部分（区分重载），规则：

- 仅保留**类型**，不含参数名：`add(int a, int b)` → `add(int,int)`。
- 保留指针/引用/const 语义：`const char* s` → `const char*`；`int& x` → `int&`。
- 数组退化为 `[]`：`int arr[10]` → `int[]`。
- 函数指针参数记 `(*)`：`int (*cb)(int)` → `int (*)`（保留类型与 `(*)` 之间的空格）。
- 成员函数指针参数同记 `(*)`，被声明实体名取 `*` 后的标识符：`int (Svc::*pm)(void)` → QN 参数 `int (*)`、形参名 `pm`（不把 `Svc::*` 当作限定作用域）；完整声明类型 `cpp.variable.decl_type` 记 `int (Svc::*)(void)`。
- 可变参数记 `...`。
- `f(void)` 等价无参 → `f()`。
- **elaborated-type 关键字从签名 QN 中剥离**：`struct SigPoint` / `enum E` / `union U` / `class C` 的参数类型记 `SigPoint` / `E` / `U` / `C`，使声明侧 `sig_tag(struct SigPoint)` 与定义侧 `sig_tag(SigPoint)` 得到相同 QN（§8.3）。展示用 `cpp.function.parameters` 仍保留原文。
- 模板实参**从 QN 中剥离**（`Box<int>::run` → `Box::run`），模板参数原文记 `cpp.template.params`。
- 模板实例化/特化元数据（不拆元素）：变量/字段声明类型中的实参记 `cpp.template.args`（`Box<int> b` → `["int"]`）；主模板元素聚合全部特化声明原文 `cpp.template.specializations`（`Box` → `["Box<int>", "Box<T*>"]`）；特化声明及其成员记 `cpp.template.is_specialization=true`，成员另记所属特化实参 `cpp.template.specialization_args`（`Box<int>` 的成员 → `["int"]`）。
- **显式实例化不是新定义**：`template void f<int>(...);` / `template struct Box<double>;`（tree-sitter `template_instantiation`）整节点消费，不下钻形参列表，避免把形参注册成命名空间级幽灵 Variable。
- **函数类型里的形参名不是变量**：类型别名/字段类型/形参类型以及强制转换目标、`sizeof`/`decltype`/`new` 中的函数类型形参名（`using F = void(*)(int n)`、`(void(*)(int n))p`、`sizeof(void(*)(int n))`）是类型的一部分；「返回函数指针的函数」内层函数类型的形参名（`void (*f())(int n)`）同样不是被定义函数的形参。`declarator.IsFunctionPointerParameter` 上溯穿过模板实参/限定名/类型描述符，并以「函数声明器自身的声明符是否为直接函数名」判定返回函数类型，均不产出 `VARIABLE`。

### 2.2 匿名 struct / union 的承载规则

匿名 struct/union **不产独立元素**，其字段挂到承载实体下：

| 形态 | 承载实体 | 示例 |
|---|---|---|
| `typedef struct { int x; } Point;` | typedef 名 | `Point::x` |
| `struct { int a; } obj;` | 变量名 | `obj::a` |
| `struct Outer { struct { int a; } pair; };` | 外层字段名 | `Outer::pair::a` |

### 2.2.1 控制流语句作用域

C/C++ 允许在控制流语句头部声明变量，其作用域是**该语句本身**（含语句体），而不是外层函数体。Collector 为这类语句创建/复用**语句体块**（`ScopeBlock`，`容器QN::block$N`），头部声明挂到该块下：

| 形态 | 头部声明归属 | 示例 |
|---|---|---|
| `if (int x = f(); x)` / `if (auto p = g())` | 对应 `if` 体块 | `f()::block$1::x` |
| `for (int i = 0; ...)` / `for (auto& e : xs)` | 对应 `for` 体块（range-for 变量同） | `f()::block$2::i` |
| `while (T* p = next())` / `switch (int k = ...)` | 对应语句体块 | `f()::block$3::p` |
| `try { } catch (const E& e) { }` | 对应 `catch_clause` 体块 | `f()::block$4::e` |

- 块编号由容器内 `#block` 计数确定性推导，与同名普通变量解耦（§2.3.1）。
- 语句体本身若已产 `ScopeBlock`（`compound_statement`），头部声明复用同一块；`else`/`catch` 等 body-like 子节点沿用外层计数，避免块号重排。
- Resolver 的 `scopeChain` 对「位于语句头部（条件/初始化/更新表达式）的节点」补入对应语句体块，使头部表达式中的变量读取解析到该块声明，且不会跨函数误绑同名变量。
- 注意：此处描述的是**结构归属（CONTAIN）**。头部声明的初始化 ASSIGN、条件/自增中的 USE 等**动作关系**的 Source 归属外层函数，与结构归属刻意不同，详见 §3.4。

### 2.2.2 friend 声明

`friend` 声明**不产独立元素**，而是：

- 在宿主类元素的 Mores 中记录：`cpp.class.friend_types`（`friend class X;` 的类型文本列表）、`cpp.class.friend_functions`（`friend void f(int);` 的 `名(签名)` 列表）。
- 非限定的友元函数声明（`friend void f(Outer&);`）额外注册为**命名空间级 `FunctionDecl`**，使其可被调用解析与 ImplLink 配对。
- Extractor 产出 `FRIEND` 关系：Source = 宿主类，Target = 友元类型 / 友元函数（按命名空间上溯 + 文件内短名解析）。
- 语法错误/宏污染下 `friend class X;` 可能被降级解析为普通 `declaration`（首 token 为 `friend`）。Collector 按声明文本兜底识别，提取友元类型写入 Mores 并跳过，避免产出幻影 `VARIABLE`。

### 2.3 声明 / 定义双元素

`FunctionDecl`/`MethodDecl` 与 `Function`/`Method` **成对共存**，QN 相同、Kind 不同：

- 全量索引键为 `QN + "|" + Kind + "|" + Path`，两者不互相吞并。
- `FindByQualifiedName` **定义优先**：先注册声明、后注册定义时定义覆盖声明；纯声明（无定义）仍可命中。

### 2.3.1 同名共存与 `$N` 消歧

`$N` 后缀只在「同一文件、同一容器、同一 Kind」内对重名计数，键为 `名字 + 签名 + "|" + Kind`（`assignQN`）。据此：

| 场景 | 是否产生 `$N` | 说明 |
|---|---|---|
| 跨文件同名（`static` 函数、多个示例 `main`、合并副本） | 否 | 靠索引键的 Path 维度共存（见 §2.3.2） |
| 不同 Kind 同名（`typedef struct X {...} X;` 的 STRUCT 与 TYPE） | 否 | QN+Kind 才是元素身份；tag 与 typedef 以同 QN 不同 Kind 共存 |
| 同文件 namespace 重开 | 否 | namespace 恒用裸名（`assignQN` 对 `model.Namespace` 直接返回），子元素前缀不被 `$2` 传染 |
| 同文件同容器同 Kind 重名（条件编译多分支定义、非法重定义） | 是 | 真实多分支定义，语义正确 |
| Lambda / ScopeBlock | 是（独立计数） | 计数键为 `#lambda` / `#block`，与同名普通变量解耦 |

### 2.3.2 全局索引与可见性

C/C++ 的全局索引由 `x/cpp/context.NewDefinitionIndex` 提供（`core.DefinitionIndex` 实现），维护三个索引：

| 索引 | 键 | 用途 |
|---|---|---|
| `qnIndex` | `QN\|Kind\|Path` | 全量去重/共存；声明与定义同键时定义覆盖声明 |
| `primaryIndex` | 裸 `QN` | `FindByQualifiedName` 的 O(1) 查找，定义优先 |
| `overloadIndex` | 不含参数的 QN | `FindOverloadCandidates`，参与 Kind 为 Function/Method/FunctionDecl/MethodDecl |

已知边界：`primaryIndex` / `overloadIndex` 仍以**裸 QN** 为键。当同一 QN 在多个翻译单元出现（`static` 函数、`inline`、匿名 namespace 的 `$anon` 实体）时，`FindByQualifiedName` 只返回其中一个，无法表达 per-TU 可见性。这是索引层的独立设计问题，**不应**用 `$N` 解决（加后缀反而破坏跨文件合法共存）。

per-TU 可见性由 `core.FileVisibility` 提供：`x/cpp/context` 的 `VisibleDefinitions(fromFile)` 返回「本文件 + include 可达文件（精确/后缀匹配）+ 全局作用域定义」的近似视图。宏展开与 include 目录搜索不在建模范围；Resolver 尚未接入该视图（见 §7.2「无 include 可见性」）。

### 2.3.3 most vexing parse（变量构造 vs 函数声明）

`T x(Y(a, b));` 在块/文件作用域按 C++ 消歧规则实为**变量构造**（`x` 用 `Y(a, b)` 初始化），但 tree-sitter 会解析为函数声明。`helper.VexingInit` 识别三种形态：

- **单参数函数类型**：唯一参数是「返回 `Y`、接收 `a,b` 的函数类型」——参数类型是具名类型（`type_identifier`/`qualified_identifier`/`template_type`）且带**非空** `abstract_function_declarator`。
- **单参数裸名**：`T x(a);` 的唯一参数是裸 `type_identifier` 或 `qualified_identifier`（无声明器），实为用值 `a` 构造 `x`（如 `std::ifstream f(file);`、`vector<mwSize> dims(num_axes);`、`vector<float> window(E::NUM);`）。仅在**块作用域**成立，且声明类型必须是具名类型。`qualified_identifier` 与裸 `type_identifier` 一样无法从语法上区分「值」与「类型」，按既有启发式一律视为值。
- **多参数裸名/函数调用/下标**：`T x(a, b, c);` / `T x(f(), y);` / `T x(a[i]);` 的每个参数是裸 `type_identifier`/`qualified_identifier`，或是「函数调用形态」——`type_identifier`/`qualified_identifier`/`template_type` + `abstract_function_declarator`（`f()` 被解析为「返回 `f` 的函数类型参数」），或是「下标形态」——同前缀 + `abstract_array_declarator`（`a[i]` 被解析为「`a` 的数组类型参数」，实为下标表达式）。调用/下标表达式不可能是参数类型，故一律按值处理。仅在**块作用域**成立（文件/类作用域的同形写法是函数原型），且声明类型必须是具名类型（`void f(Foo, Bar);` 的 `void` 被排除）。

- Collector 在 `declaration` 中把此类声明器重分类为 `VARIABLE`；`decl_type` 只取基类型，不含初始化器文本。类体内不允许括号初始化成员，故 `field_declaration` 不重分类。
- Extractor 为同一形态产出构造器/被调者的 `CALL`（`cpp.rel.ast_kind=vexing_init`）与各实参的 `USE`；多参数形态按栈对象构造解析真实构造器元素（无显式构造器时不产 CALL）。函数调用形态的实参（`f()`）产出 `CALL f` 而非 `USE f`。
- 空实参（`T x(Y());`）是经典函数声明，不重分类；真正的函数类型参数（`void f(int g(int));`）返回类型为基本类型，不受影响。
- **条件表达式初始化器**：`const T& x(cond ? a : b);` / `T x(*this);` 的参数列表含三元运算符或 `this`，不可能是合法参数类型，块作用域下同样重分类为变量（`helper.IsExpressionInitializedDecl`）。该形态不产 `vexing_init` CALL，初始化器表达式按普通变量初始化处理。

### 2.4 展示层三字段（NamespaceQN / EnclosingQN / TypeQN）

Collector 末尾（Step 5，全部定义注册与 namespace 汇总之后）统一填充，仅用于展示，不参与符号解析：

| 字段 | 取值规则 | 示例 |
|---|---|---|
| `NamespaceQN` | 元素所属**最近外层 namespace** 全 QN；无 namespace 为空 | `ns::Outer::Inner::field` → `ns` |
| `EnclosingQN` | 元素**直接词法外层**（即 `ParentQN`） | `ns::Outer::Inner::field` → `ns::Outer::Inner` |
| `TypeQN` | 元素所属**最外层具名宿主类型**（Class/Struct/Enum）；类型元素取自身所在最外层类型 | `ns::Outer::Inner::field` → `ns::Outer` |

关键规则：

- **File 元素三字段恒空**。
- **类型元素**（Class/Struct/Enum）的 `TypeQN` 取自身所在的最外层类型：`ns::L1::L2::L3` → `ns::L1`。
- **函数/方法**的 `TypeQN` 为空（函数不是类型）；自由函数内的局部类型 `TypeQN` 也为空。
- **重开 namespace** 同名即同一实体，不参与 `$N` 消歧：两次 `namespace ns_reopen {}` 都产出 `ns_reopen`，其下子元素前缀保持 `ns_reopen::Second`，因此 `ns_reopen::T` 引用可直接解析、跨重开块的声明/定义可配对。
- **跨文件类外定义**（源文件不写 `namespace {}` 块，仅限定定义）沿父链回退推导：`ool_no_block::Remote::method(int)` → `NamespaceQN=ool_no_block`、`TypeQN=ool_no_block::Remote`。
- **类外嵌套类定义保留嵌套名后缀**：`template <typename T> class Outer<T>::Inner {...}` 归一化时只剥离外层模板实参、保留 `::Inner` 后缀，QN 为 `Outer::Inner`（不是 `Outer`），其成员挂在内层类下。若按首个 `<` 截断，会把 `Outer<T>::Inner` 误归为 `Outer`，导致内层类元素丢失、成员被错误挂到外层类。限定名允许跨行书写（`Outer<T>::\n    Inner` / `Outer<T>::\n    subrange::\n    iterator`），归一化先去除换行/缩进再拼 QN，避免空白进入 QN 段并传染成员。
- **using-directive 类外定义前缀补全**：`using namespace muduo::net;` 之后定义 `const int Buffer::kSize`，首段 `Buffer` 是裸名、不是已知 namespace/类型、且全局存在唯一同名类型 `muduo::net::Buffer` 时，QN 补全为 `muduo::net::Buffer::kSize`，并同步整棵子树（嵌套类型/成员/函数）与展示层三字段；同名类型有歧义则保持原 QN。
- **匿名 namespace**（`$anon`）与具名 namespace 同等对待，可作为 `NamespaceQN`。
- **嵌套 inline namespace**：`namespace A::inline B` 中 `inline` 是修饰关键字而非名字段，QN 取 `A::B`（不保留 `inline B`）。
- **裸宏调用/@指令 + 声明/说明符/声明器误解析还原**：裸宏调用/@指令行紧跟 `namespace/class/struct/union/enum/template/using/typedef/extern…` 等声明、类体访问说明符 `public:/private:/protected:`、或析构/运算符声明器（`~D()` / `operator bool()`）时，tree-sitter 会把关键字/说明符当成元素名、真实名塞进 `ERROR`、甚至丢失析构函数。由解析层 §5.10 `normalizeDeclarationDecorators` 等长置空装饰行后语法正确解析（不产以关键字/说明符命名的幻影元素），Collector 不再做逐关键字补丁。
- **类型位置排除命名空间**：`new Foo` / 转换 / `throw T(...)` 的类型目标不接受与真实类型同名的 NAMESPACE；`throw Exception(...)` 中 `Exception` 是模板形参时不产依赖。

已知边界：

| # | 边界 | 说明 |
|---|---|---|
| E1 | typedef 承载的匿名 struct | `typedef struct { int x; } Point;` 的字段 `Point::x` 的 `TypeQN` 为空（typedef 不是具名类型 kind） |
| E2 | 变量承载的匿名 struct | `struct { int x; } obj;` 的字段 `obj::x` 的 `TypeQN` 为空 |
| E3 | 跨文件嵌套类型 | 类外定义且本文件不可见父类型链时，`TypeQN` 只能取 QN 结构可判定的层级 |
| E4 | 单段限定定义的宿主歧义 | `GlobalCls::method(int)` 这类单段前缀无法区分「全局类型」与「namespace」；全局存在唯一同名类型时按 using-directive 规则补全前缀，否则按类型处理（`NamespaceQN` 留空） |
| E5 | 同 QN 跨 Kind 的 TypeQN 查找 | `typedef struct X {...} X;` 的字段 `X::f` 的 `TypeQN=X`，但裸 QN 主索引可能返回 TYPE 而非 STRUCT；消费方判定「是否具名类型」时须按 QN 汇总全部 Kind（展示层不变量测试即如此） |
| E6 | 基类型 vs 完整声明类型 | `cpp.variable.raw_type` / `cpp.field.raw_type` 是**基类型**（保留模板实参，剥离 cv/`*`/`&`/数组/函数指针），供 Binder/Resolver/Extractor 解析依赖；完整声明类型另存 `cpp.variable.decl_type` / `cpp.field.decl_type`（如 `int*`、`const Foo&`、`int[4]`、`void (*)(int)`），供展示层使用。类外定义 `T S::x = ...` 的限定作用域 `S::` 不属于类型，`decl_type` 只保留 `T` 及声明器中的指针/数组限定符（`int* S::p` → `int*`）；成员指针 `int (Svc::*pm)(void)` 的 `Svc::` 属于类型，保留。两者并存，不要用 `decl_type` 做类型解析 |
| E7 | `cpp.namespace` 语义 | 与展示层 `NamespaceQN` **同源**：最近外层 namespace 全 QN，无则空。类/函数内的成员（如 `CStruct::a`、`c_func()::local`）其值仍为空，**不是**直接父容器 QN。跨 TU 可见性判定用 `EnclosingQN==""`（真正全局作用域），不能用 `cpp.namespace==""`（否则类/函数成员会被误判为全局可见） |
| E8 | 返回类型：基类型 vs 完整声明类型 | `cpp.function.return_type` 取自声明的 `type` 字段，是**基类型**（不含声明器中的 `*`/`&`/cv，如 `Operated& operator+=` 记 `"Operated"`、`const char* f()` 记 `"char"`），供依赖解析（配 `return_type_with_qn`）；完整返回类型另存 `cpp.function.return_decl_type`（`"Operated&"`、`"const char*"`、`"S&&"`），供展示层使用。尾置返回类型 `auto f() -> T` 两者均取 `T`（非占位符 `auto`）。转换运算符的完整目标类型同时进入 QN（`operator S&()` / `operator S*()` 不再坍缩）。非类型声明说明符 `constexpr`/`consteval`/`constinit`（tree-sitter 会把「类型在前、说明符在后」如 `unsigned constexpr` 并入单个 `sized_type_specifier` 的文本）在 `declarator.NormalizeTypeText` 统一剥离，不进入 `return_type`/`return_decl_type`，否则类型解析失败导致 `return_type_with_qn` 为空、RETURN 丢失。同一入口还把**基类型区**的 `const`/`volatile`/`_Atomic` 规范为「限定符前置 + 固定序」（`unsigned const`→`const unsigned`、`unsigned const volatile`→`const volatile unsigned`），使声明侧与定义侧的等价 cv 拼写得到相同签名 QN；仅作用于首个 `*`/`&`/`[` 之前，`T* const`（指针自身限定）不前置，含 `<`/`(` 的模板实参与函数类型整串不动 |
| E9 | 函数指针字段：字段 + 方法槽 | `void (*fn)(int);` 同时产 `FIELD Owner::fn`（数据成员，承载 `cpp.field.decl_type`/`raw_type`/`type_with_qn`）与 `METHOD Owner::fn(int)`（可调用槽，`cpp.method.is_function_pointer_slot=true`）。字段新增 `cpp.field.is_function_pointer=true`、`cpp.field.signature`（如 `void(int)`）；`Owner::fn(...)` 的 CALL 目标为方法槽（`Target.Kind=METHOD`），带 `cpp.call.is_indirect=true`。赋值/比较仍指向 FIELD。字段类型为 typedef 别名时，`cpp.field.type_with_qn` 保留展开类型，另存 `cpp.field.type_alias`（如 `cJSON_bool`） |
| E10 | 作用域块种类 | `SCOPE_BLOCK` 带 `cpp.block.kind`（`if`/`else`/`for`/`while`/`do`/`switch`/`case`/`try`/`catch`/`compound`）。函数体不单独建 SCOPE_BLOCK（避免局部变量 QN 多一层 `block$N`），由 `FUNCTION`/`METHOD` 元素带 `cpp.block.kind=function_body` 与 `cpp.block.is_function_body=true` 表示 |
| E11 | 函数式转换后跟 `<` | `if (unsigned(x) < unsigned(y))` 这类「类型(表达式) < 类型(表达式)」被 tree-sitter-cpp 当作模板实参起始误判产生 `ERROR`，其后的 `}` 可能被吞入 `ERROR` 致作用域塌陷（函数跨度异常增大、后续顶层 namespace 被并入函数）。属 grammar 歧义，未做等长归一化（难以在不改变语义的前提下消除），列为已知边界 |

## 3. 关系覆盖（DependencyRelation）

### 3.1 结构关系

| 关系 | 说明 |
|---|---|
| Import | 文件级 `#include`。`"foo.h"`（项目内）按路径后缀匹配 File 元素；`<stdio.h>`（系统）产外部 File 符号。`cpp.rel.include.is_system` 标记。C++20 `import foo;` / `import <x>;` / `import "x.h";` 同样合成 Import，`cpp.rel.import.is_module=true`；`export import` 另记 `cpp.rel.import.is_export=true` |
| Contain | 层级拓扑：File → 顶层元素、Namespace → 子 Namespace、Namespace → File、类/结构体/枚举 → 成员、函数 → 局部变量/块/Lambda。去重键为 `(SourceQN, TargetQN, TargetKind)`：同一元素的多树条目只产一条；声明与定义 Kind 不同，各自都有父级入边 |
| Extend | C++ 继承（`base_class_clause`），基类名按当前命名空间补全后解析。基类名用 `BaseClassName` 归一化：剥离模板实参但保留其后的 `::Inner` 段（`Outer<T>::Inner` → `Outer::Inner`），嵌套基类不被截断成外层模板 |
| Override | 派生方法 → 基类方法（`virtual`/`override` 标记，沿基类链同名同参匹配）。类表按「同 QN 定义优先于前向声明」构建，前向声明不遮蔽定义、不丢失基类链 |
| Parameter | 函数/方法形参类型（`cpp.rel.raw_text`） | 形参原文可能带参数名（`const Foo& value`），解析前剥离末尾参数名；多词内置/限定类型（`const int`、`unsigned long`、`long long`）的末词是类型本身，不剥离，否则目标退化成 `const`/`unsigned` 关键字。同名目标多槽（`f(size_t, size_t)`）各产一条，靠 `raw_text` 区分，属口径特性 |
| Return | 函数/方法返回类型（`void` 不产） |
| TypeArg | 变量/字段类型 + 模板实参（`Foo<Bar>` 的 `Bar` 各产一条；嵌套模板实参递归展开，如 `vector<shared_ptr<X>>` 的 `X`）。目标必须是类型实体（CLASS/STRUCT/ENUM/TYPE 等）：非类型模板实参（`Enum::LAZY`、字面量、表达式）与宏语句不产 TYPE_ARG |
| Friend | 友元声明（Source = 宿主类，Target = 友元类型/函数），见 §2.2.2 |
| ImplLink | 声明-实现链接（定义 → 声明），见 §4 |

### 3.2 动作关系（带 Location）

| 关系 | 触发点 | 说明 |
|---|---|---|
| Call | `call_expression` / `field_initializer`（委托构造）/ `binary_expression`（运算符重载） | 自由函数、`obj.method()`、`ptr->method()`、`Class::staticMethod()`、`ns::func()`、Lambda 变量调用、函数指针变量调用 `fp(args)`（按初始化器绑定）、**函数指针字段调用** `ptr->fn(args)`（目标为同名方法槽 `Kind=METHOD`，带 `cpp.call.is_indirect=true`）、委托构造 `C() : C(args)`；`a + b` 先按左操作数类型命中成员 `T::operator+`，否则按 2 形参自由函数 `operator+(A,B)`（形参类型近似匹配操作数） |
| Create | `new_expression` | C++ `new T(...)`；同时产构造器 CALL |
| Cast | `cast_expression` / `static_cast` 等 | C 风格 `(T)x`、括号操作数 `(T)(x)`（tree-sitter 解析为 `call_expression`，括号内为已知类型时产 CAST）与 `static_cast<T>(x)`；`(void)x` 抑制形态不产。显式转换的模板实参是**类型**而非运行时表达式，`walk` 跳过其 `template_argument_list`，避免 tree-sitter 把成员函数指针类型 `void (A::*)(const string&)` 解析成嵌套 `call_expression` 后产出指向 `void`/`int` 等基本类型的幻影 CALL。C 风格转换的类型若被同作用域局部变量遮蔽（`x * (n) + x % (n)` 被 tree-sitter 误判为 `(n)` 转换），变量不是类型，不产 CAST |
| Assign | `assignment_expression` / `init_declarator` / `field_initializer` | 含变量初始化与构造器成员初始化列表 `: a(x)` |
| Use | `identifier` / `field_expression` / `qualified_identifier` / `field_declaration.default_value` | 变量/字段/枚举常量读取；类内默认成员初始化值（`static const T x = Enum::V;`）按字段为源产 USE，`type`/`declarator` 不产。裸标识符解析不到源码符号时，仅回退匹配**对象式宏**（`cpp.macro.is_function_like=false`）；函数式宏名后无 `(` 不是宏调用，避免同名函数式宏（如 gtest `TEST`）被误判为使用。函数式宏调用（含链式成员式 `obj.MACRO(args)`）解析不到源码函数时产 USE→MACRO，而非外部 CALL |
| Throw | `throw_statement` | 异常类型（`throw new T` / `throw T(...)` / `throw var`） |
| Capture | 由 Lambda 的 USE/ASSIGN 推导 | 目标为 Lambda 作用域外的局部变量 |

### 3.3 Source 定位

动作关系的 Source 取**包含该节点的最内层可执行元素**（区间最小者）：

- Function / Method / Lambda / ScopeBlock / Field 均可作 Source。
- 局部 Variable **不作 Source**（其初始化表达式归属所在函数）；仅全局 Variable 可作 Source（初始化表达式归属变量自身）。

### 3.4 结构归属 vs 动作归属（控制流头部声明）

控制流语句头部声明的变量（`for (int i = ...)`、`if (int x = ...)`、`catch (E e)`）存在两种归属口径，二者**刻意不同**且各自正确：

- **结构归属（CONTAIN）**：变量元素挂在语句体块 `block$N` 下（§2.2.1），反映其**词法作用域**是该语句。
- **动作归属（ASSIGN/USE 等）**：头部初始化的 ASSIGN、条件/自增中的 USE，Source 取包含该动作节点的最内层**可执行元素**（§3.3）。语句体块的区间是执行体（`compound_statement`），头部 init/condition 位于其之前，故 Source 上溯到外层函数/方法。

以 `for (int i = 0; i < 3; i++) { int loop_body = i; }` 为例：

| 关系 | Source | 说明 |
|---|---|---|
| CONTAIN | `f()::block$2` → `f()::block$2::i` | 结构：`i` 的词法作用域是 for 语句 |
| ASSIGN | `f()` → `f()::block$2::i` | 动作：for-init 由函数执行 |
| USE | `f()` → `f()::block$2::i` | 动作：条件 `i<3` 由函数执行 |
| CONTAIN | `f()::block$2` → `f()::block$2::loop_body` | 结构：`loop_body` 属 for 体块 |
| ASSIGN | `f()::block$2` → `f()::block$2::loop_body` | 动作：循环体语句由 for 体块执行 |

这与 Java 实现口径一致：**结构关系按词法作用域，动作关系按最内层可执行容器**。因此「变量归属 `block$N`」与「其初始化/条件动作归属函数」并不矛盾，二者描述的是不同维度。

## 4. 声明-实现链接（ImplLink）

### 4.1 配对模型：签名配对，不靠文件名

真实工程存在多种头↔源形态，故**不按同名 basename 推断**，而是按函数签名配对：

| 形态 | 处理 |
|---|---|
| 1 头 ↔ 1 源（`util.h` ↔ `util.cpp`） | 签名配对自然命中 |
| 1 头 ↔ 多源（`big.h` 声明 5 个函数，分散在多个源文件定义） | 签名配对跨文件命中 |
| `static` 自由函数（内部链接） | **不参与配对** |
| `static` 成员函数（类内声明 + 类外定义） | **参与配对**（外部链接） |
| 同一函数在多个头文件声明 | 定义与**全部**声明分别建链 |
| 同一 QN+签名在多个文件各有定义（条件编译桩类、合并副本、inline 分支） | **每份定义各自建链**：去重键含定义文件路径，避免后到定义被误判为重复而丢失 |
| 声明所在头文件与定义文件不在同一翻译单元 | **不配对**：C++ 定义必须能看到其声明，否则会把不同翻译单元中同签名的独立函数（如各测试程序的 `main`）误配。“同一翻译单元”判定：二者互为（传递）include 闭包，或存在同时（传递）包含二者的共同头（见下条） |
| 声明头末尾 `#include` 实现头（`iostream.hh` → `iostream-impl.hh`，类外成员定义写在 impl 头中） | **配对**：`iostream.hh` 的 include 闭包含实现头；含 `iostream.hh` 的 TU 先见声明、再见定义，属同一 TU |
| 声明头与实现头由第三个头共同包含（`rpc.hh` 同时 `#include` `rpc_types.hh` 与 `rpc_impl.hh`） | **配对**：二者存在共同（传递）包含者；Linker 用反向 importers 索引求祖先集合交集判定同一 TU |
| 多个目录存在同名头文件（各示例工程各有 `ofApp.h`） | include 解析按「包含文件同目录 → 根相对精确 → 路径后缀择近（公共目录前缀最长，同分取字典序最小）」只解析出**一个**目标；否则全部同名头文件互相可见，声明-定义交叉配对会呈乘积级膨胀 |
| Windows 反斜杠 include（`#include "..\ofApp.h"`、`<sub\foo.h>`） | Collector 存储前统一把 `\` 归一为 `/`；Linker/上下文解析与 Extractor 查找再做一次防御性归一，跨平台行为一致 |
| 只声明无定义（`extern int extFunc()`） | 声明照常产出，**不建 ImplLink** |
| 全局变量 `extern` 声明 + 定义（`extern int g;` ↔ `int g = 0;`） | 按 `QN + 原始类型` 配对，建 ImplLink（`cpp.is_declaration=true` 端为声明） |
| `extern int g = 0;`（带初始化器的 extern） | 是**定义**，不标声明，不作为 ImplLink 声明端 |

### 4.2 签名格式

```
<函数名 QN（不含参数列表）>(<规范化参数类型列表>)
```

例：`add(int,int)`、`app::Box::twice(int)`、`ns::C::operator=(const Widget&)`。

- 函数名 QN 含 namespace / 类前缀，可区分重载与同名；尾部参数列表先剥离，避免与参数列表重复。
- 参数类型以 Binder 的 `cpp.function.parameters_with_qn` 为基（已展开 typedef/using、剥离 `struct/class/union/enum` tag、数组/指针退化），再从原始文本补回 `const`/指针/引用限定，保证 `f(S)` 与 `f(const S&)` 不误并。
- 基本类型等价拼写归一：`unsigned`→`unsigned int`、`signed`→`int`、`long int`→`long`、`unsigned long int`→`unsigned long`、`short int`→`short`。
- **三层配对键（优先级从高到低）**：
  1. **精确 QN**（折叠空白）：声明与定义 QN 完全一致，最可靠。
  2. **短签名**：函数名 QN 保留完整作用域，参数类型用源码拼写（不做 typedef 展开）并剥掉各 `::` 链的命名空间限定。覆盖「声明写短名、定义写全限定名」（`event_args` vs `xtd::event_args`）。不能用展开后的 `WithQN` 做这一层：`action`/`func` 都展开成 `delegate` 会把不同重载抹平。
  3. **展开签名**（规范化参数类型）：仅当该签名下**只有一个未配对定义、声明端也只有一种 QN 拼写**时才配对；存在多个候选说明无法区分具体重载（如 `continue_with(xtd::action&&)` 与 `continue_with(xtd::func&&)` 展开同型），跳过以避免交叉误链。

  三层均要求声明与定义在同一翻译单元（含传递 include 闭包）。关系去重键仍按定义/声明 QN + 路径。
- **元素 QN 的参数类型取源码拼写**（仅做 elaborated-type 剥离与基本类型等价拼写归一，不解析命名空间限定）。因此同一函数在声明侧写 `xtd::array`、定义侧写 `array` 时，两侧元素 QN 不同；这是 QN 口径而非配对错误，由上面第 2 层「短签名（剥命名空间限定）」桥接，ImplLink 仍正确指向。审计中形如「ImplLink 两端 QN 仅差参数限定符」的告警属此类口径，不是关系误识别；需要完全一致的 QN 时必须两侧统一书写（或改用解析后类型，当前不这么做以避免把 `action`/`func` 等同型别名抹平）。
- 签名写入关系 Mores `cpp.rel.impl_link.signature`。
- 变量签名 = `<变量 QN>|<规范化类型>`（如 `extern_var|int`），避免同名不同类型误配。规范化与函数参数同口径：对 raw_type 与展开后的 type_with_qn（typedef/using 展开、elaborated-type 剥离）各产一个候选键，并做基本类型等价拼写归一（`long int`→`long`、`unsigned`→`unsigned int`、`struct X`→`X`）。声明与定义任一等价拼写命中即配对（如 `extern sz_t v;` ↔ `unsigned long v;`、`extern logger v;` ↔ `seastar::logger v;`）。写入 Mores 的签名固定由**定义端**元素推导（函数取定义端规范化签名，变量取定义端首选规范形式、优先展开后的 `type_with_qn`），不取「先创建索引项元素」的拼写，也不随候选键的 map 迭代顺序变化；声明端未解析的 `Dep` 不会覆盖定义端的 `st::Dep`。关系输出顺序由统一的 `model.SortRelations`（Type → Source → Target → Location → Mores）确定，extractor 并行 append 与 linker map 汇总的插入顺序不构成契约。

### 4.3 方向

`ImplLink: Source = 定义（Function/Method/Variable）→ Target = 声明（FunctionDecl/MethodDecl/Variable）`。关系 `Location` 取定义端位置。

## 5. 条件编译策略

tree-sitter **不做宏展开**，条件编译各分支在 AST 中互斥，且常把语法结构劈裂（`#if` 落在函数体/初始化列表中间）。引擎采用「双树解析 + 分支回补 + 分支标注 + 多树去重」策略：解析与回补在 Parser 层完成（`x/cpp/preproc`），标注与元素合并由 Collector 完成，关系去重由 Extractor 完成。

### 5.0 双树模型（核心）

同一份源码字节解析两棵树，二者共享同一套字节坐标：

| 树 | 来源 | 特点 |
|---|---|---|
| **投影树** `projTree` | `Parse(preproc.Project(content).Source)` | 语法干净（每组只剩一个分支），QN 稳定；**只覆盖一个分支** |
| **原始树** `rawTree` | `Parse(preproc.NormalizeMacros(content))` | 保留 `preproc_ifdef/preproc_else` 节点，**全部分支都在**；可能含 `ERROR` |

- 原始树也做类型注解宏归一化（`NormalizeMacros`），与投影树同口径，否则 `struct GTEST_API_ Foo` 会被解析成函数。
- **投影等长**（`len(proj.Source) == len(content)`）→ 两棵树的所有节点共享同一套 `StartByte/EndByte`，元素合并与关系去重只需比较整数，无需映射表。
- 退化判定 `projDegraded(projTree, rawTree)`：投影后顶层非 namespace 节点最大跨度 > 2×原始 + 500 行时，投影树不可用，改以原始树为主树（`rawTree` 置 nil）。
- **相同源码只解析一次**：投影与原始源码经同一宏归一化后若逐字节相同（无有效条件分支、无归一化差异），两棵树必然等价，跳过原始树解析与分支回补（`parse.raw_skip_identity`），该文件 `parse_count=1`。

### 5.1 投影（Parser）

解析前把每组 `#if/#ifdef/#ifndef/#elif/#else` 中**未被选中**的分支按字节替换为空格：

- 投影结果与输入**等长**，Location（行列号）无需映射；AST 节点的字节偏移可直接用于原始源码取文本。
- 指令行本身也置空格，避免 `#` token 进入 AST。
- 未选中分支中的 `#include/#define/#undef/#pragma` 默认保留（`Options.KeepIncludes=true`），保证 IMPORT 关系不因投影丢失；其条件标签由 `Dropped` 区间回填。
- `#if 0` 只丢弃**恒死的 `#if` 分支**；`#elif/#else` 分支无法静态判定真假，按「多收」原则保留（记入 `Dropped` 而非死区，由原始树补元素，组内 include 亦保留）。
- 分支选择：优先选首个**括号平衡**的分支（避免 `#if` 劈裂的语法片段）；`Options.Branch=N` 可指定统一分支序号（1 起，零值表示按 `Pass` 策略）。
- 续行处理：多行指令（`#if ... \`）与保留的多行宏（`#define M(x) \`）必须整组置空/整组保留，否则悬挂反斜杠会把后续行甚至 `#endif` 吞进宏体。
- **`#pragma` 行统一置空**（`preproc.BlankPragmaLines`，等长）：`#pragma` 不定义符号，但当它出现在函数参数列表/成员初始化列表中间时（如 gtest 构造函数初始化列表里的 `# pragma warning(...)`），tree-sitter 会把构造函数体误判为 namespace 结束，导致其后的定义丢失外层 namespace 前缀（如 `testing::internal::X` 退化为 `testing::X`）。置空后投影树可正确解析。

### 5.2 元素合并（Collector）

Collector 依次遍历三组树根收集元素，`AddDefinition` 按 `QN + Kind + Path` 幂等去重（全局索引/导出维度）：

1. **主树**（投影树；退化时为原始树）
2. **原始树**（`RawRoot()`，非 nil 时）——补齐嵌套组合与其余分支的元素
3. **分支回补树**（`AltRoots()`，仅当原始树不可用时存在）

原始树本身在语法未被劈裂时就是全分支树（实测 raw 无 ERROR 比例：caffe 93.8%、property_tree 79.5%、cJSON 51.9%、protobuf 45.3%、cpp-httplib 40.9%、DuckX 30.0%），因此**大多数文件无需逐分支再投影**。

- 原始树补元素会引入 `$N` 变体（同一符号在两个分支各出现一次 → QN 消歧），这是真实的多分支定义，语义正确。
- 类外定义（`void C::f(){}`）共享 QN、不参与 `$N` 消歧：两个分支对同一方法各定义一次时，文件内**保留两个定义条目**（`DuplicateDefinitionKeeper`，仅当两者对应不同 AST 字节区间），使两个分支的顶层语句都能经区间索引映射到该元素、各自产出动作关系。全局索引/导出仍按 `QN + Kind + Path` 去重，元素不翻倍；结构性关系（Extend/Parameter/Return/TypeArg/Friend）按元素身份只处理首个条目，不随定义条目翻倍。
- 嵌套组合（`#ifdef OUTER` × `#ifdef INNER` 的 4 种组合）只有原始树能全覆盖；`Branch=N` 是统一序号，无法枚举笛卡尔积。

### 5.2.1 分支回补（Parser，兜底路径）

仅当**原始树不可用**（退化回退，或 `rawTree.HasError()`）时，Parser 才按 `preproc.Groups(src)` 对每个条件组**逐组覆盖**再投影并解析，得到补充树（`SourceFile.AltRoots()`）。

- **逐组覆盖**（`Options.GroupStart` / `GroupBranch`）：每次只把目标组切到其第 2..N 个分支，其余组保持首分支。统一 `Branch=N` 会把外层组也切走，遮蔽内层组的候选分支（如 `#ifdef USE_OPENCV` 内的 `#ifdef CPU_ONLY ... #else`）。
- 必须**多遍**：tree-sitter 一次只解析一棵树，互斥分支无法共存于同一 AST；且同一文件内不同条件组的分支数不同，单遍无法同时覆盖所有组的第 N 分支。
- 代价：补充树数量 = Σ(每组分支数 − 1)。原始树无 ERROR 时跳过该路径，省掉全部补充解析。
- 去重与预算：对**原始投影源码**做哈希粗去重，仅对唯一候选做宏归一化；归一化后再按哈希去重并计入解析预算。整文件投影完全相同的选项只解析一次，避免重复归一化/解析。
- 流式分批：投影/归一化按批（16 个选项）处理，批内并行、批间释放，避免大文件同时驻留数十份投影源码（峰值内存从 `选项数 × 文件大小` 降为 `批大小 × 文件大小`）。预算耗尽后直接停止剩余投影。
- 单文件解析预算按体积收紧：<1MB 为 64 次，1–4MB 为 16 次，>4MB 为 8 次；超限记录 `parse.alt_truncated` 并写入文件 warnings。
- 边界：逐组覆盖覆盖「单个组切到非首分支、其余组首分支」的组合；多个嵌套组需同时切到非首分支的笛卡尔积仍只有原始树能全覆盖。

### 5.3 分支标注（Collector）

- 条件区间来自投影结果（`Regions` 选中 + `Dropped` 未选中），元素起始字节落在哪个区间就写 `cpp.condition`（如 `#ifdef FOO` / `#elif defined(BAR)` / `#else`）。
- 嵌套条件取**最内层**标签。
- 同一符号在不同分支下的多个定义会同时出现（QN 相同按 Kind 共存，重名时 `$N` 消歧）。

### 5.4 投影退化回退

投影移除 `#if` 节点后，tree-sitter 的错误恢复可能把后续成千上万行吞进单个节点（典型触发：含 `//` 的字符串出现在 `ASSERT_ANY_THROW(...)` 之类的宏实参里）。Parser 用已解析的原始树做对比：若投影后顶层**非 namespace** 节点的最大跨度 > 2×原始 + 500 行，则**改以原始树为主树**（保留 `preproc_*` 节点，语法结构正确），`rawTree` 置 nil 避免重复遍历。此时条件标签仍由投影区间回填。

### 5.5 动作关系多树提取（Extractor）

`extractActions` 遍历 `FileContext.ActionRoots()` 给出的全部树根（主树 + 原始树 + 回补树），每条关系按 `(RelType, StartByte, EndByte)` 去重。回补树只遍历其相对主树**新增可见**的分支体区间（`AltSpans`，由投影 `Regions` 差集得到），避免对整棵树重复解析：

- **为什么必须去重**：同一动作节点在多棵树中都存在，直接遍历的重复率实测 caffe 64.9%、cpp-httplib 73.2%、DuckX 69.1%、protobuf 48.9%、cJSON 41.0%、property_tree 28.9%。
- **为什么键不含 Source/Target**：同一字节区间在不同树中解析出的 Source/Target 一致（`Definitions()` 已合并、resolver 确定性）；若真不一致，取首棵树结果更稳定。
- **死区**：`#if 0` 区间（`preproc.Result.Dead`）内的动作不产关系；Collector 侧同样跳过死区元素与 include，保证元素与关系口径一致。
- **关系覆盖**：CALL（自由/成员/构造器，含栈对象构造 `T x(args)` / `T x{args}`、花括号临时对象调用 `T{}(args)` → `T::operator()`、立即调用 lambda `[](){...}()` → Lambda 元素）、CREATE、CAST、ASSIGN（含构造器初始化列表与指定初始化 `P p{.x=1}`；下标/解引用根赋值 `arr[i]=v` / `*p=v` / `(*p)[i]=v` / `*(p+i)=v` / `*(p++)=v` / `this->field[i]=v` 回溯到基对象变量或字段（`this->field` 本身即字段，不下钻到 `this`））、USE（含 `using ns::f;` / `using Base::m;`、`namespace na = ns;`、宏使用 `MACRO(...)` / `MACRO` → MACRO 元素）、THROW；调用表达式模板实参 `make_shared<Foo>()` 产 `TYPE_ARG Foo`；限定名/成员模板调用（`std::make_shared<Foo>()`、`obj.method<Foo>()`、`obj.template dep<Foo>()`）由 `callTemplateName` 递归定位包在 `qualified_identifier`/`field_expression`/`dependent_name` 内的 `template_function`/`template_method` 后同样产出。
- **索引**：`sourceOf` / 声明作用域按文件预构建「按 Start 排序的区间索引」二分定位；项目内 include 按 basename 分桶索引，避免每个动作节点 / include 重复线性扫描全部定义。

### 5.6 `#if 0` 死区

`preproc.Result.Dead` 只记录 `#if 0` 组的**恒死 `#if` 分支**区间（`Region.Dead=true`）；`#elif/#else` 分支按「多收」原则记入 `Dropped`（非死区），其代码由原始树补入。原始树会保留死区代码，因此：

- Collector 在 `collectBasicDefinitions` 入口与 `walkIncludes` 中跳过死区节点；
- Extractor 在 `add` 中跳过死区节点。

**判定必须要求「完全包含」**（`start >= r.Start && end <= r.End`），不能只看起始字节：tree-sitter 的错误恢复会在死区边界产出跨区 `ERROR` 节点（起点在死区内、终点在区外，实测可跨 667 行），只看起点会把 `#endif` 之后的整段正常代码误判为死区而丢弃（cpp-httplib `test.cc` 曾因此丢 315 个元素）。

死区代码**不入图**（不产元素、不产关系），也不打 `cpp.condition` 标签——它永远不会被编译，不应参与架构度量。

> **「多收」原则**：条件编译无法静态求值时，一律倾向保留（多收）而非丢弃（漏收）。`#if 0` 只对**文本精确匹配**的 `#if 0` / `#if (0)`（可带尾注释）生效，且只丢弃恒死的 `#if` 分支；`#if 0L`、`#if 0 && X`、`#if false`、`#if defined(NEVER)` 等语义恒假但文本不匹配的形式不识别为死区，其代码按普通条件分支保留（可能多收，但绝不漏收）。

### 5.7 宏归一化（`preproc.NormalizeMacros`）

tree-sitter 不展开宏，装饰性/注解性宏会破坏语法结构（把类型解析成函数、把函数体解析成文件级块）。投影树与原始树解析前都先做**等长**宏归一化，把宏名/实参按字节置为空格，保证 AST 节点字节坐标仍可映射回原始源码（Collector 从原始源码按字节区间取文本）。

管线（`normalizeTypeMacros`，全部等长）：

1. `typeMacroBeforeRe` / `typeMacroAfterRe`：置空 `class GTEST_API_ Foo`、`struct Foo GTEST_API_` 中的类型注解宏（允许 `:`/`{` 出现在下一行）。**`class`/`struct`/`union`/`enum` 关键字不当类型名**——`enum class E {` 的 `class` 与 `E` 必须保留，否则全大写枚举名（`E`/`COLOR`）会被误判为宏而置空，导致 ENUM 元素丢失。
2. `normalizeProtoMacros`：行首 `MACRO(type) fn(` 的返回类型宏调用改写为 `type` + 等长空格（恢复函数声明）。控制流头宏（展开体为 `for(...) for(...)`，语句体由调用点提供，如 `SCOPE_(init) stmt;`）不按返回类型宏处理：其首参是语句初始化而非返回类型，保留会残留 `int v = 42 use(v);` 非法语法。`normalizeCXKeywords` 另外等长置空 C++/CX 扩展关键字前缀（`ref`/`value`/`interface` 后跟 `class`/`struct`）与类名后的 `sealed`，使 `ref class App sealed` 按标准 class/struct 解析，而非误判为函数。
3. `normalizeTypeNameFunctionMacros`：`class GTEST_1_TUPLE_(T) {` 置空类型名后的宏实参、保留宏名作类型名；若宏调用 `)` 之后（可跨行）紧跟真正的类名标识符（注解式宏 `class BOOST_ASIO_DEPRECATED_MSG("...") basic_io_object`），则连同宏名一并置空，避免宏名被当作类型名、真实类名被当作声明符。**类名占位宏**（宏展开体含 `class/struct/enum/union + 标识符` 的类头形态，如 xtd 的 `class test_class_(foo) {`）则相反：保留单标识符实参、置空宏名与括号，恢复 `class foo`。宏名不再限定全大写，靠展开体形态与 GTEST 这类「宏名即类名」区分。**函数名占位宏**（展开体自带 `void <参数>()` 的 `test_method_(foo)`，用法 `auto test_method_(foo) {`）另行等长改写为 `foo()`（保留其前返回类型），使函数体恢复为普通函数定义。该改写把实参搬到宏名原位置，属于**非空白改写**：AST 中函数名节点的字节区间在原文里对应宏调用片段（`test_method_(test`），必须上报 `SyntheticIdent` 让解析层用归一化文本覆盖原文，否则 Collector 按区间取文本会得到垃圾名。类名占位宏保留实参在原位，不涉及该问题。
4. `normalizeStatementMacros`：逐行处理
  - 独占一行的对象式宏（Unity `EXPECT_ABORT_BEGIN`）置空；
  - 行首连续对象式宏 + 内置/限定类型（`GTEST_NO_INLINE_ std::string`）置空；
  - 限定符后的函数式宏（`static GTEST_ADD_REF_(...)`）连同平衡括号置空，但**只接受全大写宏名**：混合大小写的函数式宏可能是与构造函数同名的守卫宏（类后 `#define MutexLockGuard(x) error ...` 经项目级并集在构造函数处可见），若把 `explicit MutexLockGuard(...)` 当返回类型宏置空会抹掉构造声明符；
  - 整行单个函数式宏调用且不带分号（`GTEST_DISABLE_MSC_WARNINGS_PUSH_(4180)`）置空；
  - 整行单个函数式宏调用带分号且展开体为声明（首 token 是声明关键字/访问说明符/内置类型关键字，或形如 `Type(args); ...`，如 `DISABLE_COPY_AND_ASSIGN(C);`、`STRINGPIECE_BINARY_PREDICATE(<, <)` 展开为 `bool operator<`）置空；语句式宏（断言等）保留以维持调用关系；
  - 紧邻 `operator` 之前的对象式宏（`PUGIXML_FUNCTION operator&&`）置空；
  - 函数声明符之后的尾随宏（`f() PUGIXML_NOEXCEPT {`）置空；
  - 声明位置的类型宏（`CK_LIST_ENTRY(T) field;`、`typedef PH_STAILQ_HEAD(a, b) name;`）**只置空实参、保留宏名作类型**；未展开时宏实参首个标识符会被当成元素名（字段名错成 `T`）或整段 typedef 退化 ERROR，别名元素丢失；
  - 声明符末尾的对象式属性宏（`uint32_t seqno CK_CC_CACHELINE;`、`ph_job_t j CK_CC_CACHELINE;`）置空；否则整个成员/变量退化为 ERROR 而丢失。前一个 token 必须是标识符/`]`/`)`（不接受 `*`，避免把 `typedef int *PTI3;` 的全大写别名当属性宏），且前一词不是 `return` 等语句关键字（保护 `return __FUNCTION__;` 的预定义宏改写）；`typedef` 行尾标识符是别名（`typedef LIST_HEAD(, T) TD;` 的 `TD`），不按属性宏处理；
  - 队列类型宏后的指针声明符（`LIST_HEAD(a, b) *hmap;`）：与值声明符同样只置空实参、保留 `*` 与名字；
  - 行首守卫宏（展开体以 `if` 开头，如 `dbg_ifb (cond) return;`、`dbg_ifb (cond) {`）等长改写为 `if` + 空格，保留条件表达式与后续语句/块。改写前按展开体形态分流：**前缀守卫**（展开体最后一个 `if`/`for`/`while`/`switch` 只给出条件头，语句体由调用点提供，如 `dbg_ifb`、`SYNCHRONIZED`、`if constexpr`）保留实参；**自带语句/块**（如 `if (!(ok)) { return; }`）仅在跨行实参、后接 `;` 或后接表达式链运算符（`ALOG_TRACE(tag) << x;`）时保留实参（`if (args)` / `if (args);` 语法合法，可继续提取 USE/CALL），单行且无 `;`、或同行只跟注释时整段置空，避免改写后的悬空 `if` 把后续语句/`}` 当作条件体，进而使整个作用域被错误吞并。前缀守卫的判定还包括「条件头之后只留占位标识符」的形态（`AUI_NULLSAFE(s)` → `if(...)_tmp`，调用点补 `->f()`）；实参括号配平会跳过字符串/字符字面量与注释，避免 `Consume(")")` 内的 `)` 提前闭合；
  - 宏调用实参表尾逗号（`nop_return_if(x, )`、`dbg_return_sif(f(...), /* nothing */)`）置空逗号（跳过块注释），等价于省略空实参；
  - 初始化器中的对象构造宏（`static HEAD(...) v = LIST_HEAD_INIT(v);`）等长改写为 `= 0`，避免宏名被注册成幻影函数、真实变量丢失；
  - 跨行宏实参含 `struct`/`class`/`union`/`enum` 类型标签（`CK_STACK_CONTAINER(struct T, st, cb)`）且展开后是独立声明时整段置空；否则 tree-sitter 把类型标签当声明并吞掉后续返回类型，下一个函数名退化为 `void`；
  - 函数式属性宏调用（展开体为空/纯属性，如 `CASABLANCA_DEPRECATED("..." "...")`）整段置空，**右括号跨行时**在整段源码上配平括号，避免属性宏残留在返回类型前劈裂整个 class（否则 `template<...> class X` 的 `class` 被吞进 ERROR，成员被上提为命名空间级函数）；
  - 行尾形如 `NAME(...)` 的函数式宏调用，若下一非空白字符是 `:`（构造器成员初始化列表），说明它是**声明符**（名称恰好形如宏名，如 `EXTENDED_OVERLAPPED(...)`），不置空，否则声明符被抹掉、`:` 成为悬空 ERROR；
  - 行首对象式宏只有当其展开体为空/纯属性、或该宏在本文件不可见（按宏名形态兜底）时才置空；已知且展开体是真实类型/值的宏（`#define __int64 long long`）保留，避免返回类型被误当可见性宏抹掉。属性对象宏的递归判定支持多级别名（`#define A` / `#define B A`），并内置常见平台调用约定（`CALLBACK`/`WINAPI`/`APIENTRY` 等）；宏展开体为 `throw()` 的动态异常规范也按纯属性处理。函数式属性宏的展开体若以标准属性 `[[...]]` 开头（如 `ABSL_DEPRECATE_AND_INLINE()` → `[[deprecated]] ABSL_REFACTOR_INLINE`），剥离属性块后递归判定其余别名是否为属性对象宏；
  - 多行函数式宏调用后接成员访问（`ABSL_FLAG(...)\n    .OnUpdate(...)`）时**不置空**：它是表达式链的一部分，置空会让 `.OnUpdate` 成为悬空 ERROR。
5. `normalizeTestMacros`：`TEST(args) {` 改写为等长 `void <首个标识符>() {`，让测试体成为函数作用域而非文件级孤儿块。函数名取 args 首个标识符以保持与原始字节一致；实参列表允许跨行（`TYPED_TEST(Suite,\n    Name) {`），括号在整个源码中配对，改写保留原区间换行（落在合成声明内部的换行移到声明之后），避免投影合并行影响 `//` 注释与行结构。字符串实参（doctest `TEST_CASE("...")`）无法对齐，列为已知限制（§7.2「字符串实参测试宏」）。合成函数位于命名空间作用域，但 Resolver 将其函数体中的 `this` 绑定到同名测试套件类（见 §4 接收者形态表 `this->` 行）。类型参数化测试宏（`TYPED_TEST`/`TYPED_TEST_P`）的合成函数额外记录 `cpp.template.params=<typename TypeParam>`，使测试体中的 `TypeParam` 按 fixture 类型参数处理：函数式转换 `TypeParam(x)` 不产外部 CALL，局部变量/模板实参中的 `TypeParam` 不产 TYPE_ARG。

`normalizeDeclarationMacroDefs` 处理「宏生成函数声明/定义」的通用形态（yomm2 等方法 DSL）：`MACRO(ret, name, (params)) { body }` 与 `MACRO(ret, name, (params));`。这类宏体（BOOST_PP 等）无法展开，tree-sitter 会把 `MACRO(args) {` 误解析成名为宏的伪函数（实参当形参），或对无体调用报 ERROR 并级联污染后续声明（`int main(` 丢失），进而产生文件作用域孤儿 `block$N`。规则按**语法形态而非宏名**识别：行首（可带 `template<...>` 前缀）的已知函数式宏调用、实参中存在「紧跟合法声明符名之后」的整体括号形参元组、调用后进入声明符终止形态（直接 `{`/`;`，或经过 `const`/`&`/`&&`/`noexcept(...)`/`override`/`final`/尾置返回 `->`/`= 0|default|delete`/函数 try 块等后缀），且调用点位于声明作用域（命名空间/类，不在函数体内——避免把断言类表达式语句宏误改成伪函数）。函数名取形参元组紧邻的前一个实参（支持 `::` 限定名、模板方法 `f<...>`、`operator=`、析构 `~T`；限定名合成类外成员定义），形参取该元组内容；返回类型统一写 `void`（不展开无法确定，且不进 QN），析构名不带返回类型，尾置返回形态用 `auto` 占位。改写为非空白改写，上报 `SyntheticIdent` 供解析层覆盖原文；等长约束下放不下时**跳过**而非截断名字或丢弃形参。该规则只处理「带形参元组」的形态，`register_classes(a,b,c);` 等无元组的注册宏不误伤；构造函数初始化列表（`:`）不在识别范围（合成 `void Ctor(...) : base(...)` 非法），列为既定边界。Boost.Test 的 `BOOST_AUTO_TEST_CASE`/`BOOST_AUTO_TEST_SUITE`/`BOOST_FIXTURE_TEST_CASE`（宏体在外部 boost 头，项目内不可见）并入 `normalizeTestMacros` 的已知测试宏表。外部 Boost 属性宏（`BOOST_NORETURN`/`BOOST_NOINLINE`/`BOOST_FORCEINLINE`/`BOOST_NOEXCEPT`/`BOOST_CONSTEXPR` 等）并入 `builtinAttributeMacros` 按属性置空。

`normalizeSyntaxKeywords` 处理少量 tree-sitter-cpp 不接受、语义上可安全剔除的语言形态（全部等长）：C 复数类型说明符 `_Complex`/`_Imaginary` 置空（`float _Complex` 退化为 `float`，元素保留但类型文本丢失复数性）；`extern template ...` 显式实例化声明置空 `extern`（按 `template_instantiation` 解析，不产新元素）；`using typename Base::x;` 置空 `typename`；GCC `__restrict`/`__restrict__` 置空；标准属性 `[[...]]` 整段置空；`(min)()`/`(max)()`/`(lowest)()`（规避 Windows min/max 宏的括号声明符）去掉名字两侧括号；形参默认值 `= {}` 改写为 `= 0 `；无名指针形参默认值 `X<...>* = nullptr` 置空 `*`；行首裸 `operator=(rhs);` 等长改写为 `*this   =`（返回类型写在上一行的 `operator=(参数) {` 是函数定义：括号配平后紧跟 `{`、参数跨行、`noexcept` 等限定符、`;` 或 `= delete/default/0` 时不改写；括号后为 `const/volatile/&` 等引用形参形态的也按声明处理）；预定义宏按语义等长改写（`__FILE__`/`__DATE__`/`__TIME__`/`__TIMESTAMP__`/`__func__`/`__FUNCTION__` → 空字符串字面量 `""` + 空格，`__LINE__`/`__COLUMN__` → `0` + 空格），因为 BDE 测试驱动惯用 `cout << "Error " __FILE__ "(" ...` 把字符串字面量与预定义宏并列，tree-sitter-cpp 会判为 ERROR 并级联吞掉后续定义；这些宏不产生 MACRO 元素，改写不损失宏 USE，字符串/字符字面量、注释与预处理指令行内的同名文本不改写。`normalizeTemplateParamSyntax` 另行处理模板形参默认值：`EnableIf<...>* = nullptr` 的 `*`、`class P = T*` 末尾 `*`、`class P = const T` 前导 `const/volatile`、`typename C = void()` 的 `()` 均等长置空；C++20 概念约束形参（`convertible Return`、`convertible... Args`）的小写概念名等长改写为 `typename`。模板形参不进入 QN，Mores 从原始源码按字节区间取文本，故这些改写不影响产出。

跨行的语言形态统一在整缓冲区上处理，不依赖逐行规则（逐行规则在关键字与操作数之间出现换行/空行/注释时会静默失效）：`normalizeExternTemplate` 处理 `extern\ntemplate class X<int>;`；`normalizeConstevalIf` 允许 `if` 与 `consteval` 之间是任意空白、换行、注释及 `!`；`normalizeControlKeywordMacros` 的 pending 状态会跨空行、单行注释与多行块注释持续到真正见到宏名。`matchAngleClose` 对括号/方括号内的 `<`/`>` 不配平，因此 `typename X<(N > 0)>()`、`typename X<decltype(a > b)>()` 中作为关系运算符的 `>` 不会被误当模板右界。

表达式位置的依赖类型初始化（`typename X<...>(...)`、`typename X::Y{...}`）由 `normalizeTypenameFunctionalCast` 在整缓冲区上统一处理并置空 `typename`：tree-sitter-cpp 不接受 `typename` 出现在函数实参/初始化器位置，跨行形态（`priv(other, typename conjunction<...>())`）会把**整个调用表达式**判成 ERROR，使该函数体内全部 CALL/USE 静默丢失。匹配要求 `typename` 后是「限定名（每段可带模板实参，支持 `::template`，允许前导 `::`）紧跟 `(` 或 `{`」，并跳过注释、字符串与预处理指令行；声明/基类/`using`/返回类型/模板形参中的 `typename` 原样保留。该规则取代原先逐行、只识别单行 `{`/`(` 的处理，单行与跨行形态口径一致。

实现上按「对象 + 规则」组织（`x/cpp/preproc/`）：`Catalog`（catalog.go）统一回答宏名/种类与展开体角色（`MacroRole` 位掩码：属性/类型/声明/守卫/控制流/拼接/默认值），规则只按「位置 + 角色」决策；`Document`（document.go）持有只读 `src` 与等长 `out`，所有写入经 `Blank/Rewrite`；`normalizePipeline`（macro.go）登记顶层阶段顺序；行内规则以 `lineNormalizers` 注册表（rules_line.go）按顺序执行，文件级规则为 `fileNormalizers`（按规则族拆在 rules_attr.go / rules_decl.go / rules_testmacro.go，共享词法辅助在 rules_file.go）；词法/括号辅助在 scanner.go，非宏语言形态在 syntax_fixups.go；跨 parser/preproc/helper 共用的字节级原语（`skipQuoted` / `lineEnd` / `isIdentChar`）统一在 `x/cpp/scan`，换行截断/是否含换行等口径由参数显式表达。`Document.Claim` 记录 token 归属，表达规则优先级：高优先级规则改写后，低优先级规则跳过同一 token（例如守卫宏改写为 `if` 后，声明类型宏规则不再把其条件实参当类型宏实参置空；守卫宏自身是否继续整段置空由 `blankLeadingMacros` 按展开体形态一次决定）；文件级规则同样需让出守卫宏等由行级改写的 token。行首三条互斥规则（限定符返回类型宏 → 守卫宏 → 独立语句宏）已合并为 `blankLeadingMacros`，一次读取首 token 后按优先级分派，避免重复扫描与顺序覆写。新增宏形态时优先扩角色或在注册表登记规则，避免在多个 pass 里追加位置守卫。

Qt/AUI 惯用法的若干等长归一化：`typeMacroBeforeRe` 允许类名后跟 `final`/`sealed`；`attributeObject` 支持多 token 属性组合（`GLM_FUNC_QUALIFIER` → `GLM_CUDA_FUNC_DEF GLM_INLINE`）；可见性/导出/调用约定宏（`API_*`、`*_EXPORT`、`*_IMPORT`、`ZEXPORT`、`JNICALL` 等）在任意位置置空；`emit`/`Q_EMIT` 置空；展开体为 `public`/`private`/`protected` 的访问说明符宏（`signals:` → `public:`）等长改写为展开体；展开体以 `[&]`/`[=]` 结尾的 defer 宏（`AUI_DEFER { ... };`）后接块时置空宏名；展开体以 `:` 开头的**基类子句宏**（`#define static_ : xtd::static_object`，用于 `class console final static_ {`）与以 `->` 开头、前一 token 为 `)` 的**尾置返回宏**（`#define async_ -> task<>`）置空宏名，恢复为 `class console final {` / `auto f() {`（基类/返回类型因宏不展开不建模）；展开体**恰为纯 lambda 捕获头**（`#define delegate_ [&]`）的对象宏，调用点后接 `{`/`(` 时把宏名等长改写为捕获头（`[&]`），使 `x += delegate_{...}` 成为 lambda 表达式而非复合字面量（后者块内 `;` 会被判 ERROR）；展开体直接以 `{` 开头的块包装宏（BDE 的 `BSLMA_TESTALLOCATOR_EXCEPTION_TEST_BEGIN(alloc) { ... }`）后接块时整段置空（宏名 + 实参），使用户块成为普通复合语句，避免被解析成无返回类型的伪函数并污染内部块 QN；此判定不校验宏种类，因为项目级宏并集可能取到同名宏在另一文件的另一种形态；本文件不可见的全大写语句宏后跟「标识符 + `.`/`->`」（`ASSERT_OK obj->f()`）置空宏名。两点保守处理：`operator` 紧邻前的对象式宏仅在其为属性宏时置空（项目级宏并集可能含真实类型宏，如 sqlite3.c 的 `#define float sqlite_int64`，置空会抹掉 `float operator()(...)` 的返回类型）；行首未知全大写宏后立即是 `A::B(`（类外定义且无额外类型 token）时保留，避免把 `ULONG_PTR Cls::method()` 误判为构造器定义并丢失返回类型。空展开的函数式宏后紧跟块时也不置空：它可能是同名函数定义，而对应 `#define` 位于另一条件分支（sqlite3 的占位宏 `#define setBinaryMode(X,Y)`），置空会让函数名与参数丢失、只剩无体名函数。

Collector 另有一处兜底：函数体内的 `obj.method() = 0;` / `mutable_size() = 0;` 会被 tree-sitter 解析成无函数体、无返回类型的 `function_definition` + `pure_virtual_clause`（与纯虚声明同形）。真实纯虚声明在类体内是 `field_declaration`，故 Collector 跳过「无 body / 无 type / 含 `pure_virtual_clause`」的 function_definition，避免产出 `outer()::method()` 这类伪函数元素。

`<关键字> <MACRO> (cond)`（对象式宏展开为 `constexpr`、空或属性，如 SaneCppLibraries 的 `SC_LANGUAGE_IF_CONSTEXPR`）：关键字集合为 `if`/`while`/`switch`/`for`/`static_assert`/`catch`/`alignas`——这些位置只允许直接跟 `(`，中间出现的标识符必为宏。`normalizeControlKeywordMacros` 逐行（并跨行处理行注释/块注释后的操作数）把宏名等长置空、保留括号实参；`if` 后仅 `constexpr`/`consteval` 两个真实关键字保留。属性宏规则若发现宏名已被该修正置空，则不再把实参一并置空（否则留下无条件的裸关键字与块，级联 ERROR 会把后续类/命名空间——尤其类外 `template <...> struct A<T>::B`——整段吞进伪函数，产生 `f()::NS::Type` 形式的错误 QN）。跳过注释、字符串与预处理指令行；真实关键字 `if constexpr`/`if consteval` 不受影响。

另有一处针对枚举的等长归一化：匿名枚举 + 非内置底层类型（`enum : interval_type { ... }`）tree-sitter 只接受内置类型作底层类型，否则把 `:` 解析成 ERROR 并把底层类型填进枚举名。`normalizeAnonymousEnumBase` 置空 `: TYPE` 保留 `enum { ... }`（匿名枚举常量挂当前容器；该形态的底层类型未单独建模）。Collector 另有兜底：若 `enum` 与 name 字段文本之间存在 `:`，判定 name 是底层类型而非枚举名，按匿名枚举处理，避免产出与 typedef 同名的伪 ENUM。

上述完整归一化（`NormalizeMacrosWith`）对**投影树、原始树与分支回补树都执行**：条件编译投影阶段只做类型注解宏归一化，语句/属性/拼接/默认实参等宏若留到解析器会破坏语法（如拼接宏包裹的 cast 类型产生畸形节点）。归一化等长，不影响投影区间与字节坐标；但 Extractor 按原始字节区间取文本时仍可能读到被置空的宏包裹符号，类型解析据此拒绝畸形类型名（见 §5.7 与 §4 类型解析）。

名字拼接宏（`#define PRIV(x) x##_suffix`）的调用若跨行（`PRIV(\n name)`），逐物理行配对找不到右括号，会在整段源码上配对括号并同样置空包装宏，避免宏名被解析成函数名。此外，Parser 解析前调用 `preproc.NormalizeMacroComments`：把 `#define` 逻辑行（含 `\` 续行）内的注释按字节置空（等长、保留换行，跳过字符串/字符字面量；注释内的行尾 `\` 是 C 预处理续行符，必须保留，否则逻辑行会在注释处提前结束、宏体尾部泄漏成源码）。tree-sitter 的 `preproc_arg` 在宏体内遇到块注释后不再把后续续行视为宏体，宏定义会提前结束、剩余宏体被当作源码解析成幻影声明/变量；置空后宏体可被完整识别，Collector 仍从原始源码按字节区间取宏体原文。该归一化只影响解析用源码，不改变元素/关系的字节坐标。

宏名识别：本文件有 `#define` 时用宏表；宏定义在被包含头文件（本文件不可见）时，按「全大写且含下划线」的宏名形态兜底（`isMacroLikeName`）。除项目内宏外，另内置少量平台/标准库宏：纯属性对象宏（`CALLBACK`/`WINAPI` 等调用约定、glibc `__BEGIN_DECLS`/`__END_DECLS`、`<inttypes.h>` 的 `PRI*8/16/32/64/MAX` 格式化串）按属性置空；纯属性函数宏（GNU `__attribute__((...))`、MSVC `__declspec(...)`）在属性调用位置连同实参置空。

宏表构建（`preproc.BuildMacroIndex`）按翻译单元（文件 + 传递 include 闭包）求可见宏，并以项目级并集兜底头文件片段场景。`.inc` 宏片段（如 protobuf `port_def.inc`、`port_undef.inc`）不在语言的扫描扩展名内，但常被头文件 include 并定义属性/可见性宏；构建宏表时会递归收集 root 下的 `.inc` 作为**仅用于宏表**的输入（不参与元素收集），否则 `PROTOBUF_NONNULL` 等宏会被当作标识符劈裂声明语法。项目级并集取「曾定义」并集（忽略 `#undef`）：成对的 `def.inc`/`undef.inc` 在文件末尾撤销宏，按最终状态会漏掉中途使用点；单文件 TU 表仍严格尊重 `#undef`。项目级并集不采纳「**定义在实现文件（`.c/.cc/.cpp/.cxx/.m/.mm`）** 的含小写字母函数式宏」（如 `#define swap(a,i,j)`）：它们多是局部辅助宏，套到无关文件会把同名真实方法/调用当成宏调用置空；此类宏只在真实可见的 TU 表内生效。**头文件里的小写函数式宏是跨 TU 公共宏，必须进并集**：否则其别名链（xtd 的 `block_scope_` → `using_` → `for`）在无关文件断链，控制流归一化失效并产生 tree-sitter ERROR。全大写函数宏（如 `SWAP`/`REQUIRE`）无论定义在何处仍进并集兜底头文件片段场景。展开体恰为 `__VA_ARGS__`（允许末尾带 `;`）的透传宏（如 `#define OF_DEPRECATED_MSG(message, ...) __VA_ARGS__`）按具名参数个数丢弃前缀实参、保留可变实参，展开体自带分号时在调用点右括号位等长补 `;`，使被包裹的声明/类恢复正常解析。声明行首的「全大写 `NAME(...)`」需区分类型产出宏与函数名：`)` 之后是 `;`/`{`/`noexcept`/`throw`/`const`/`volatile`/`override`/`final`/`requires`/`->`/`= delete`/引用限定、GCC/MSVC 属性（`__attribute__`/`__declspec`/`alignas`）或展开为函数后缀的对象宏（`API_NOEXCEPT`）时按函数声明处理，保留参数不置空（如 `int32 FPS() noexcept;`、`auto GCD(T,T) noexcept;`）；仅当其后仍有声明符（`vec_of(int) v;`、`TYPE_OF(X) (*fp)(int);`）时才按类型宏只置空实参。

### 5.7.1 平台/编译器扩展形态（`platform_fixups.go`）

tbox、OpenSiv3D 等代码大量使用「未包含系统头 + 平台宏」，这些形态不展开宏就无法解析。统一按「只改宏相关 token、保持字节长度」恢复为等价可解析结构，且不引入项目专用宏名：

- **GNU 命名可变参数宏**：`#define f(x, fmt, arg...)` 的 `arg...` 会让 tree-sitter 在 `...` 处产生 ERROR，整条宏定义异常。`blankMacroDefineVariadicParams` 只置空形参名、保留 `...`，恢复标准可变参数形态。
- **调用约定宏**：`WSAAPI`/`WINAPI`/`__cdecl` 等未包含头文件时残留在声明符中（`typedef int (WSAAPI* fp)(...)`）。`blankCallingConventionMacros` 按内置集合与宏展开链置空，保留声明符结构。
- **GNU 扩展内联汇编**：`__asm__ __volatile__("..." : 输出 : 输入 : clobber)` 的冒号操作数被大量判为 ERROR 并吞掉后续语句。`normalizeInlineAsmStatements` 按字符串感知的括号配对整段置空语句位置的汇编；`#define` 体内的 asm 不处理（避免抹掉续行反斜杠）。
- **语句前缀宏**：`tb_for_all(type, item, c) stmt;` 展开为控制流/声明序列。`blankStatementMacroPrefixes` 仅对展开体含控制流/语句（word-boundary 判定 `for`/`while`/`if`/`switch`/`do`/`else` 或含 `;{}`）的已知函数式宏置空调用、保留后续语句。
- **类型实参宏**：`tb_va_arg(args, tb_size_t*)`、`nalloc_type(n, struct kevent)` 的实参是类型语法而非表达式。`replaceTypeArgMacroCalls` 在实参含 `const/volatile/struct/union/enum/typename/class` 或 `::`、或整参为「类型名+指针」时等长替换为 `0`。
- **属性宏与 token-paste 类型宏**：`typedef __tb_pool_data_aligned__ struct` 的属性宏、`typedef __tb_typeref__(pool);` 被整体置空后产生的 `typedef ;` 均报错并丢失元素。`blankResolvedAttributeMacros`（沿宏展开链识别 attribute/aligned/declspec）与 `repairTypedefMacroOnly`（按宏体末尾 `A##P##B` 合成别名，写成 `void A<arg>B`）恢复别名元素。
- **置空后遗留的逗号**：初始化列表首元素宏被置空后留下 `{,` / `{ ,`，`removeDanglingInitializerCommas` 等长置空多余逗号。
- **Windows SAL 标注宏**：`_In_`/`_In_opt_`/`_Out_`/`_Ret_` 等未包含 `sal.h` 时残留在形参中，会把 WinMain 等声明解析成变量序列或劈裂语法。`blankBuiltinAnnotations` 按内置 SAL 集合（对象式直接置空、函数式 `_In_reads_(n)`/`_Out_writes_(n)` 连同实参置空）处理；同时覆盖 `EMSCRIPTEN_KEEPALIVE` 等导出属性。
- **Emscripten JS 内嵌宏**：`EM_JS(ret, name, (params), { js })` 展开为函数定义，未展开时整段连同 JS 体的 `(){};`/运算符被解析成大量 ERROR 与幻影变量。`normalizeEmscriptenMacros` 解析前三个实参改写为 `ret name (params) { }`（其余补空格、保留换行），并置空调用末尾 `;`（`void f(){};` 会被 tree-sitter 折叠成 declaration）；合成区间上报 `SyntheticIdent`，使 Collector 取到正确函数名与形参类型。`EM_ASM*` 整体替换为 `0`。
- **编译器内建变参/类型实参宏**：`va_arg(ap, TYPE)` 第二实参是类型语法，tree-sitter-cpp 判为 ERROR——仅把类型实参替换为 `0`，保留第一实参的 USE；`__builtin_types_compatible_p(int, float)`、`__builtin_offsetof(struct S, x)` 整段实参是类型语法，整调用替换为 `0`。
- **编译器/工具链内置限定符词表**：CUDA/OpenCL 的存储/地址空间限定符（`__global__`/`__device__`/`__host__`/`__shared__`/`__constant__`/`__managed__`/`__noinline__`/`__forceinline__`；OpenCL `__kernel`/`__global`/`__local`/`__private`/`__generic`/`__read_only` 等）、MSVC 指针限定符（`__w64`/`__ptr32`/`__ptr64`/`__sptr`/`__uptr`/`__unaligned`）、GNU 关键字别名（`__signed__`/`__volatile__`/`__const__`/`__restrict__` 等）都不是 C/C++ 关键字。未包含对应头文件时残留为标识符，会把声明劈裂成变量或直接 ERROR；`blankBuiltinAnnotations` 按内置词表逐 token 置空，保留其后的真实类型/声明名。
- **CUDA kernel 启动语法**：`k<<<grid, block, shmem, stream>>>(args)` 不是 C++ 语法，tree-sitter-cpp 在三重尖括号处判 missing。`blankCudaKernelLaunch` 把 `<<<...>>>` 整段置空，退化为普通调用 `k(args)`；模板嵌套只用单个 `<` 起始，不会误命中。
- **类型表达式 `typeof`/`__uuidof`**：GNU `typeof(x)`/`__typeof__(x)` 是类型说明符，MSVC `__uuidof(expr)` 是表达式。`replaceBuiltinTypeExpressions` 在前者位置等长写入 `int`、后者整段置空并写 `0`；跳过字符串/注释/预处理行。真实类型信息不在宏原文中，退化为 `int` 只为恢复声明结构。
- **GNU case 范围标签**：`case A ... B:`（GCC range case）不被 tree-sitter-cpp 支持。`normalizeCaseRanges` 只置空 `... B`（保留 `case A:`），字符串/注释与括号内 `...` 不误伤。
- **CUDA/MSVC 语句级宏**：`__launch_bounds__(...)`、`__pragma(...)` 既非关键字亦不在既有属性词表，登记为函数式内置标注整段置空（`__attribute__`/`__declspec`/`_Pragma` 已由属性规则处理，不重复登记）。

**非空白改写区间必须回读改写文本**：绝大多数归一化只把 token 置为空格，Collector 按 AST 字节区间回原始 `content` 取文本仍能得到真实名字。但 `repairTypedefMacroOnly` 合成出的别名（`tb_pool_ref_t`）在原文中并不存在，原文该区间是 `__tb_typeref__(pool)`；若仍回原文取文本，声明符名会变成 `typeref__(poo`、底层类型变成 `__tb`。因此归一化把「非空白改写区间」上报为 `SyntheticIdent`（`NormalizeMacrosWithAnns`），Parser 在这些区间用归一化文本覆盖 `content` 后再交给 Collector/Enricher，区间外仍是原始源码。区间等长，Location 与字节坐标不变。

### 5.8 「裸调用 + 换行 + `<<`」歧义归一化（`normalizeShiftCalls`）

tree-sitter C++ grammar 存在一处歧义：语句首的裸调用若换行后才接 `<<`，会被误判为声明，整个调用在 AST 中退化成**零宽 identifier**，调用本身及其内部实参调用全部丢失。典型形态：

```cpp
CHECK_LE(num_axes(), 4)
    << "msg";
```

解析前对 `.c` 以外的文件做**等长**归一化：用既有空白字节写入一对括号，使 grammar 按表达式解析（`(CHECK_LE(num_axes(), 4)\n    ) << "msg";`）。要点：

- 只替换空白字节，输出与输入**等长**，所有节点字节偏移与行号对原始 `content` 仍然有效；`SourceFile.Content()` 保持原始源码，文本/位置提取不受影响。
- 只处理裸标识符调用（成员/限定调用 grammar 本身可正确解析）；跳过注释、字符串、字符字面量与预处理指令行。
- 该归一化同时修复了「宏调用丢失导致整段 `#else` 分支函数被吞」的连带问题（如 classification.cpp 的第二个 `main`）。
- C grammar 无此歧义，`.c` 文件不做归一化。

### 5.9 类外析构定义「析构名 + 模板实参」归一化（`normalizeDestructorTemplateArgs`）

GCC/Clang 接受类外析构定义在析构名后重复模板实参：

```cpp
template <typename Dtype>
HDF5DataLayer<Dtype>::~HDF5DataLayer<Dtype>() { }
```

tree-sitter C++ grammar 不允许 `destructor_name` 带模板实参，会把 `~HDF5DataLayer<Dtype>` 判为 `ERROR`，导致整个析构定义（含函数体）丢失。解析前对 `.c` 以外的文件做**等长**归一化：仅当 `~Ident<...>` 前为 `::`（类外定义）且其后紧跟 `(` 时，把 `<...>` 按字节置空格（保留换行），AST 恢复为 `destructor_name [~Ident]`。

- 限定 `precededByScope`（前为 `::`）以排除 `~static_cast<Bits>(0)` 这类按位取反的转换表达式。
- 等长替换，字节偏移与行号不变；析构名文本变为 `~Ident`，与头文件声明 QN 正常配对（ImplLink）。
- 覆盖 caffe 中 `hdf5_data_layer.cpp`/`hdf5_output_layer.cpp`/`image_data_layer.cpp`/`window_data_layer.cpp` 等 4 处此前丢失的析构定义。

### 5.10 声明前置装饰行归一化（`normalizeDeclarationDecorators`）

tree-sitter 会把「前一条独立 token（裸函数式宏调用 / 对象式宏 / Objective-C `@`指令）」粘连到随后的声明关键字上，产生结构性误解析：关键字被当成元素名、真实名进 `ERROR`、类体被当成函数体。例如：

```cpp
DECL_MACRO(m)
namespace N { int a; }   // → function_definition（宏名作返回类型、`namespace` 作函数名）
class C { int a; };      // → function_definition（`class` 作函数名、C 进 ERROR、类体当函数体）
enum E { A, B };         // → declaration（`enum` 作变量名、E 进 ERROR）
```

解析前对 `namespace/class/struct/union/enum/template/using/typedef/extern/static/constexpr/consteval/constinit/inline/friend/export/thread_local/virtual/explicit` 起首的声明**以及类体访问说明符 `public:/private:/protected:`**，若其紧邻前存在「装饰行」，则把这些装饰行按字节**等长置空**（保留换行、偏移、行号），使后续声明被语法正确解析。要点：

- **装饰行判定**：`@` 指令整行；函数式宏调用 `IDENT(...)` 其后本行仅余空白/行注释；对象式宏 `IDENT` 独占一行。连续多个装饰行一并置空（否则剩余调用仍会粘连）。
- **装饰行紧跟访问说明符**（如 Qt `Q_OBJECT\npublic:`）：若不置空，tree-sitter 会把宏当成类型、`public` 当字段名、`: void f()` 当位域——方法丢失且产生以 `public/private/protected` 命名的幻影字段。置空装饰行后 `public:` 恢复为访问说明符、成员声明正确归属。
- **装饰行紧跟析构/运算符声明器**：`~` 析构函数（`MACRO\n~D();`）若不置空会整条丢失；`operator`/转换运算符（`MACRO\noperator bool() const;`）若不置空会把 `operator` 吞进 ERROR、名称退化为 `bool`。二者均纳入触发（`~` 与 `operator`），置空后恢复为正确的析构/运算符元素。
- 普通类型名/构造名（`MACRO\nFoo x;`）**不作触发**：tree-sitter 能恢复到正确声明名，且块作用域内裸调用后跟标识符可能是合法的语句式宏，置空反而会丢语句。
- **以分号收尾的 `IDENT(...);` 不视为装饰行**：它是合法 C++ 声明/表达式语句（类体内构造函数声明 `Widget();`、成员函数声明 `void f();`），分号是硬终止符、不会产生粘连，置空会误清类内声明。
- **负例保护**：裸调用后跟具体类型/表达式（`foo();\nint x`、`LOG(x)\nreturn`）、调用后同行仍有代码（`DECL(x) int y;`）、`#define` 续行体，均不改动。
- 从根上消除幻影元素与作用域塌陷，避免在 Collector 上逐关键字打补丁；`namespace` 关键字作函数名的幻影、`class/struct/union/enum…` 关键字作元素名的幻影均由本归一化消除。

## 6. QN 与解析规则

### 6.1 分隔符

- QN 分隔符为 **`::`**（`SymbolBuilder.BuildQualifiedName`，`x/cpp/symbol_builder`）。
- 文件元素 QN 为相对路径（正斜杠），与 Java 一致。

### 6.2 两段式解析

`SymbolResolver` 采用**两段式**架构（Java 为「NodeContextResolver → ExpressionSegmenter → ChainResolver」三段式）：

**段 1 归一化**：`normalize(node, src)` 把任意动作 AST 节点折叠为统一的 `expr` 描述，吸收形态差异。

```go
type expr struct {
    form     exprForm // formIdent / formMember / formScoped / formCall / formNew / formCast / formText
    node     coreast.Node
    recv     *expr    // 递归接收者
    name     string
    typeText string   // new T / (T)x / static_cast<T> 的类型文本
    text     string   // 纯文本接收者（公开 SPI 传入 receiver 字符串时）
    argc     int
}
```

覆盖的 AST 形态：`identifier`（formIdent）、`field_expression`（formMember，`argument` 即 receiver）、`qualified_identifier`（formScoped）、`call_expression`（formCall）、`new_expression`（formNew）、`cast_expression`/`static_cast`（formCast）、`template_function`、`pointer_expression`（`*p` 解引用）、`parenthesized_expression`、`subscript_expression`（`arr[i]` → formSubscript，保留容器接收者以解包元素类型）。

**段 2 查找**：`resolveExpr(gc, fc, e, want)` 只依赖 `expr`，按期望类型分派：

| want | 入口 | 行为 |
|---|---|---|
| `wantValue` | `resolveValue` | 变量/字段/枚举常量 |
| `wantFunc` | `resolveFunc` | 函数/方法（含重载挑选） |
| `wantType` | `typeOf` | 类型符号；链式场景递归 `typeOf(e.recv)` 传播接收者类型 |

查找规则：

1. 短名沿词法作用域链上溯：`ns::Class::method` → `ns::Class` → `ns` → 全局。
2. 类型解析先查精确 QN，再查文件内短名，再查全局短名；相对限定名（`core::Base`）按文件内 namespace 补全。
3. 成员查找沿类型继承链（`cpp.class.superclass`）递归。
4. 接收者类型命中 typedef/using 别名时按 `cpp.type.underlying_with_qn` 展开为底层类型（`typedef generic::raw_protocol rp; rp::endpoint()` → `generic::raw_protocol::endpoint`），避免以别名自身 QN 拼出畸形成员 QN。
5. `A::template f<X>` 的 `dependent_name` 与左嵌套限定名递归归一化，剥离 `template` 消歧符与模板实参；参数包展开（`Args...`）与函数类型文本（`void (...)`）不产外部类型目标。
6. **命名空间接收者只在目标命名空间子树内查找**：`ns::f` / `ns::v` 先查精确 QN，再查 QN 前缀为 `ns::` 的候选（覆盖 inline namespace），**不回退全局短名**。否则源码内存在 `namespace std`（gtest 等）时，`std::set` 会命中其它文件的同名方法（如 `testing::internal::ThreadLocal::set`）。
7. **限定名的构造器兜底按完整 QN 查类型**：`ns::T(...)` 用 `ns::T` 查类型，不能用短名 `T`；否则 `std::string` 会命中其它文件的同名类型（如 `testing::internal::string`），再因无构造器返回 nil，吞掉本应产出的外部函数兜底（`using std::string;` 的 USE 因此丢失）。
8. **无作用域枚举的枚举项注入直接外层作用域**：`enum Brew { CPU };` 的 `CPU` 同时可写作 `Class::CPU`（`Brew` 非 `enum class`）。成员查找在精确 QN 未命中后，检查「直接外层作用域为当前类型/命名空间、且 `cpp.enum.is_scoped != true`」的嵌套枚举项；`enum class` 的枚举项不注入。
9. **局部作用域不跨文件回退**：作用域链中函数/方法/块/Lambda 等局部作用域（QN 含 `(`）内的名字只在本文件可见。`lookupScopedSymbol` / `lookupLocalVariable` / `lookupTypeAt` / `lookupScopedFunc` 在局部作用域只查本文件定义，不做全局 QN 回退；否则两个文件各自定义的 `main` 共享 QN，会命中其它文件的局部变量（如 `main::block$1::datum`）。类/命名空间作用域仍允许跨文件查找（类外定义成员）。

**重载选择**：候选集按「类型优先、个数兜底」挑选。

1. **实参类型签名**：`callInfo` 收集实参节点与个数。变量/字段取 `cpp.variable.decl_type` / `cpp.field.decl_type`（完整类型，含 `const/*/&/[]`），base 取 `*_type_with_qn`；函数调用取 `cpp.function.return_decl_type`，**外部方法调用**（无源码元数据）查内置返回类型表 `builtinExternalReturnTypes`（如 `s.c_str()` → `const char*`）；字面量按 `const char*` / `int` / `double` / `bool` / `nullptr_t` 推断；下标元素取容器元素类型；**取地址/解引用**（`&x` / `*p`）在 `normalize` 剥离运算符之外单独调整指针层级（`&x` 指针 +1、`*p` 指针 −1），否则 `f(&local)` 会被当成值类型而与 `T*` 形参不兼容、退化为个数兜底选错重载。most vexing parse 没有 `call_expression`，由 extractor 通过 `ResolveActionWithArgs` 显式透传参数列表节点。
2. **形参类型签名**：`cpp.function.parameters` 提供原始文本（保留 cv/指针/引用/数组），`cpp.function.parameters_with_qn` 提供 base QN。声明文件上下文中未限定的 base（如 binder 锚成 `::string` 的 `string`）会按**调用点上下文**用 `lookupTypeAt` 再解析一次，以覆盖跨 TU 的 `using std::string;`。
3. **评分**：精确匹配 4 分；`T`→`const T&`、`T*`→`const T*`、`T&`→`const T&`、`T[N]`→`T*` 各 3 分；仅 cv 差异 2 分；base 不同直接淘汰；类型未知记 neutral（不淘汰）。**尾部默认形参**：形参个数 ≥ 实参个数即视为候选（元数据不保留 `= default`，合法代码中少传的尾部形参必有默认值），只对已传实参评分；形参个数 < 实参个数明确淘汰。
4. **选择顺序**：唯一最高分 → 同一函数声明/定义并列时按定义优先 → 否则回退实参个数（定义优先）→ 首个。类型信息全部未知时行为与旧版「按个数」一致。

`ResolveAction` 缩为「normalize → 按 relType 选 want」的薄分派；`ResolveVar`/`ResolveFunc` 公开 SPI 也构造 `expr` 后走同一查找路径，保证入口归一。

**为什么不需要三段式**：C/C++ 的 AST 已把 receiver 与成员名分开（`call_expression.function` 为 `field_expression`，其 `argument` 即 receiver），段 1 的归一化直接吸收该结构，无需 Java 的「向上爬升取上下文 + 拉平成链」两步；且无 `super`/`Xxx.class`/方法引用/泛型实例化等语法。

### 6.2.1 链式接收者类型传播

链式调用（`f()->g()`、`a.b.c`）在段 2 的 `typeOf` 中递归传播接收者类型，否则会退化为全局短名匹配（同名方法误命中）：

| 接收者形态 | 解析方式 |
|---|---|
| `f()->g()` | 解析 `f` 得到函数元素，取其 `cpp.function.return_type_with_qn`（退回 `return_type`）作为 receiver 类型 |
| `a.b.c` | 递归 `typeOf(e.recv)`，取字段的 `cpp.field.type_with_qn`（退回 `raw_type`） |
| `makeL1(h)->g()` | 同上，自由函数返回值作接收者 |
| `this->f()->g()` | `this` → 所属类，后续段按调用/字段继续传播。测试宏合成函数（`TEST_F`/`TYPED_TEST` 等）位于命名空间作用域，但函数体语义上是测试套件类的成员函数：`this` 绑定到套件类（合成函数名 `<套件名>[$N]` 剥壳后按类型查找），不会退化为命名空间内同名成员 |
| `this->operator!=(x)` / `this->operator*()` | tree-sitter 把显式运算符成员调用解析为 `call_expression`，function 字段退化为 `this`、运算符名落在 `->operatorX` 的 ERROR 子节点（`helper.ThisOperatorCall` 识别）。归一化为 `this->operatorX` 成员调用，命中真实运算符方法，不产 `CALL -> this` 幻影 |
| `*p` / `(expr)` | 归一化阶段剥去解引用/括号后递归 |
| `(cond ? a : b)->m()` | 三元条件表达式接收者：依次尝试 `consequence` / `alternative` 分支的静态类型（两分支同类型时即该类型），如 `(bottom.size() > 1 ? bottom[1] : blobs_[0].get())->cpu_data()` → `Blob::cpu_data` |
| `arr[i]` / `f()[0]` | 保留 `formSubscript`；静态类型取容器元素类型（`vector<T>`→`T`，`map<K,V>`→`V`）。容器原始类型文本取自变量声明或函数 `return_decl_type`（含模板实参），否则 `type_with_qn` 已剥离实参无法解包。元素类型为不带限定的嵌套类型（类内 `vector<Callback*>`）时按容器表达式所在作用域解析，命中本类的 `Callback` 而非跨文件同名嵌套类 |
| `new T()` | 直接取 `T` |
| 外部类型变量（`std::string s; s.size()`） | 声明类型不在源码中时按外部类型元素归属，产 `std::string::size`（而非退化为 `s::size`） |
| 函数内局部类型变量（`struct Local{...}; Local o; o.get()`） | `type_with_qn` 为函数作用域前缀 QN（`f()::Local`）；`BaseTypeName` 保留括号后的顶层 `::`，据此查得局部类型并解析成员，不退化外部 `o::get` |
| 智能指针/optional（`std::unique_ptr<Svc> p; p->run()`） | **仅 `->` 解包**首个模板实参，按内层 `Svc` 解析成员；`unique_ptr/shared_ptr/weak_ptr/optional/boost::scoped_ptr/linked_ptr` 均适用，**限定名包装类型按末段匹配**（`internal::scoped_ptr<T>` 同样解包）。解包后的内层类型按接收者所在作用域解析，`using std::string;`（含传递 include）优先于全局短名，避免命中其它文件的同名类型。`.` 访问的是包装类型自身方法（`p.reset()`/`p.get()`），按包装类型解析，不解包到内层 `Svc`。下标元素同理：`vector<shared_ptr<Blob>> v; v[i]->m()` 解包到 `Blob::m`，`v[i].reset()` 仍是 `shared_ptr::reset` |
| `obj(args)` 可调用对象 | 变量声明类型上的 `operator()` 重载；无匹配则不产 CALL（不误产外部函数） |
| `T(...)` 临时对象 / `throw T(...)` | 被调用名命中类型时按构造器语义：CALL 目标为**真实构造器元素**（类型优先、个数兜底选重载，含尾部默认形参——形参个数 ≥ 实参个数即候选，QN 含参数列表）；无显式构造器（隐式构造器 / typedef）时不产 CALL。临时对象的链式成员调用（`T(n).m()`）的接收者类型为 `T`（构造器 QN 识别为宿主类，见 `returnTypeOf`）。THROW 目标为类型 `T` |
| `[](int v){...}(3)` 立即调用 lambda | 段 1 保留 lambda 节点，段 2 直接命中对应 Lambda 元素 |

解析顺序：段 1 已把接收者折叠为 `expr` 子树，段 2 的 `typeOf` 直接递归该子树；仅当接收者以纯文本形式（`formText`，公开 SPI 传入 `receiver` 字符串）出现时才走文本匹配（`this` / 类型名 / 简单变量）。裸标识符作接收者时**变量优先于同名类型**（`obj.method()` 语义）。

限定名 `scope::name` 的左侧是嵌套名限定符，只能是命名空间/类，**不能是变量**：解析时走 `scopeReceiverType`（类型/命名空间优先），避免同名变量遮蔽命名空间（`db::GetDB` 中的 `db` 不应命中变量 `db` 的成员）。`using namespace ns;` 引入的命名空间参与类型查找：`db::DB` 会尝试 `ns::db::DB`，`db` 本身解析为 `ns::db`。

已知边界：接收者为外部类型的方法时，返回类型无法解析（无源码符号），链在此处断开并退回短名兜底。

限定调用（`std::max(...)`、`ns::f(...)`）按命名空间/类型作用域查找，局部同名变量（如 `Dtype max = ...;`）**不遮蔽**限定名；仅非限定调用 `f(...)` 才检查局部可调用变量并抑制外部函数兜底。

**宿主类字段遮蔽**：成员函数体内的非限定裸名 `f(args)` 按 C++ 名字查找先查类作用域，字段 `f` 会隐藏命名空间/全局的 `f`。字段为函数指针时解析到同名 METHOD 方法槽；`std::function` / 模板参数类型等可调用字段没有静态目标，不产 `CALL`，也不得退化为其它类的同名方法或外部函数（如 crow `wvalue::execute` 的 `f(txt)` 不应命中 `is_before_handle_arity_3_impl::f`）。

### 6.3 typedef / using 别名链

- Collector 记录 `cpp.type.underlying`（底层类型文本）。
- **using 声明优先于别名展开**：`using ns::T; T x;` 先按 using 目标限定名解析，再展开别名链。否则全局短名别名（其它文件的同名 typedef）会抢先命中，把 using 引入的外部类型错误绑定到源码类型。
- **using 声明优先于全局短名（调用位置）**：`using ns::T; T(...)` / `using ns::f; f(...)` 的非限定调用必须解析到 using 目标，不能退化为全局短名。源码内目标交给 `resolveExpr`（函数/构造器）；外部目标以 using 目标限定名兜底为外部符号，避免命中其它文件的同名函数（如 `using boost::filesystem::path; path(...)` 命中 gtest 的 `path`）。
- **前导 `::` 的 using 声明**：`using ::ns::T;` 中 tree-sitter 把外层 `qualified_identifier` 的 `name` 字段解析为内层限定名（`ns::T`），Collector 取最后一段作为短名、并去掉目标前导 `::`（`ns::T`）。否则别名不注册，裸名 `T` 会退化为全局短名命中其它文件的同名类型（如 gtest 的 `proto2::Message` 遮蔽 `google::protobuf::Message`）。
- **前导 `::` 的调用按绝对 QN 解析**：`::g_global_fn(...)` / `::testing::PrintToString(...)` 只在全局/绝对 QN 查找（`lookupAbsoluteFunc`），不补当前命名空间前缀，避免 `::accept` 命中 `sockets::accept`；命中源码全局函数时返回源码元素，否则兜底外部符号。
- Binder 在类型绑定时**递归展开**别名链（最多 8 层防环），再解析为 QN。别名链展开到**模板类型参数**时停止：`using ParentType = P` 的 `P` 不是可解析类型，不能按文件短名命中另一类的 `using P = int;`；此时保留别名自身 QN（与模板别名退化口径一致）。Resolver 侧对底层为模板参数的别名返回“类型未知”，不拼 `ParentType::method` 幻影。
- **别名查找按作用域优先级**（`findAliasElem`）：限定名精确 → owner 词法作用域上溯（`Outer::Inner::v` 先查 `Outer::Inner::alias_t`）→ 文件内短名 → 全局短名（**仅唯一候选**）。全局存在多个同名别名时视为歧义、不展开，交给 `ResolveType` 按文件作用域解析。这保证嵌套类遮蔽与跨文件同名 typedef（`value_type`/`size_type`）各按自身作用域展开。
- **类体内的 using 声明不是文件级类型别名**：`using Base::member;` / `using Base::Base;` 只把基类成员/构造器引入派生类，不向文件或命名空间作用域引入类型。Collector 为 using 声明维护「类型位置」视图（`UsingTypeAlias`），仅文件/命名空间作用域的 using 进入；类型解析（`ResolveTypeText`/`lookupTypeAt`/传递 include）只查该视图，成员与函数查找仍用全量视图。否则 `using Base::Response;` 会让同文件裸类型名 `Response` 解析成 `Base::Response`，成员调用 QN 退化为 `Base::Response::method`。
- **类型别名的跨文件/跨作用域可见性**：文件内短名回退要求别名所在命名空间是使用点的词法祖先；跨文件全局短名回退只接受**全局作用域**别名。命名空间/类内的成员别名（`rpc::Skeleton::Request`）对未 include 它的文件不可见，不能被裸名 `Request` 命中并展开成 `Operation::Request`。
- **模板别名退化保护**：`template<class T> using Vec = T*;` 的底层展开为模板变量 `T`（无意义），此时保留别名自身 QN（`Vec`）而非 `T`。
- **concept 不参与别名展开**：C++20 concept 的 `cpp.type.underlying` 是约束表达式（如 `sizeof(T) <= 4`）而非类型，元素带 `cpp.type.is_concept=true`；Binder 的别名查找与底层类型绑定均跳过 concept，避免同名类型引用被约束表达式污染。
- **匿名承载 typedef 不展开**：`typedef struct {...} Point;` 的底层文本是匿名结构体（`struct { int x; int y; }`），不是可解析的类型名；此时别名本身即目标类型，Binder 直接绑定到 `Point`。否则变量的 `cpp.variable.type_with_qn` 会退化为匿名结构体文本，`p.x` 的接收者类型解析失败后退回全局短名扫描，命中同名参数/变量（结果随并行收集顺序变化而不确定）。
- **函数指针别名不展开**：`typedef void (*cb_t)(int);` 的底层记完整形态 `void (*)(int)`，Binder 识别函数指针形态后保留别名自身 QN（不退化为返回类型 `void`）；`cb_t` 变量的 `type_with_qn` 指向 `cb_t`。
- **多词基本类型**：`unsigned long long` / `long double` / `unsigned int` / `signed char` / `long long` 等由 `IsPrimitive` 按「全部 token ∈ 算术关键字集合」识别为 `PRIMITIVE`，不再落为外部类型；`const`/`volatile` 在 `BaseTypeName` 中剥离。
- **模板类型参数不绑定同名 typedef**：`template <typename Dtype> class Blob` 中的 `Dtype` 由 `helper.TemplateParamNames` 从 `cpp.template.params` 解析（支持多参数、默认实参、`typename...`、concept 约束），Binder 命中后保留裸名，不展开到其它文件的同名 typedef（如 `python/caffe/_caffe.cpp` 的 `typedef float Dtype;`）。Extractor 在 PARAMETER / RETURN / TYPE_ARG 中同样跳过模板参数，避免 764 条误指向；变量类型同时检查 `raw_type` 与展开后的 `type_with_qn`（局部 `typedef TypeParam Dtype;` 展开后才是模板参数名），调用模板实参（`f<TypeParam>(...)`）也按所在元素（含 TYPED_TEST 合成函数及其嵌套块）的 `cpp.template.params` 跳过。Resolver 的 `typeOf`（C 风格转换 `(Dtype)1.` / `(const Dtype*)` 走此路径）在 `lookupTypeAt` 前也用 `templateParamAt` 守卫，模板参数不命中其它 TU 的同名 typedef（否则产出指向 `caffe::Dtype` 等错误 CAST）。
- **传递 include 的命名空间感知 using**：本文件未直接 include 时，Binder/Resolver 沿 include BFS 查找传递头文件中的 `using X;`（`cppctx.TransitiveUsingTarget`）。using 声明记录所在命名空间 QN，仅当 `aliasNS == useNS` 或 `useNS` 以 `aliasNS::` 为前缀时可见；全局 using 对所有作用域可见。例如 blob.hpp 经 `common.hpp` 的 `using std::string;`（位于 `namespace caffe`）把 `string` 解析为 `std::string`，而非 gtest 的 `testing::internal::string`。
- **命名空间别名依赖边**：`namespace a = ns;` / `namespace a = ns1::ns2;` 产声明作用域→目标的 USE；目标为源码命名空间时指向源码元素，外部命名空间（`google` / `boost::python`）兜底为外部 `NAMESPACE` 元素，不静默丢弃（与 `using namespace` 口径一致）。
- **using-directive 记录与相对解析**：`using namespace A::B;` 的限定目标（`qualified_identifier`）会记入 FileContext 的 `usingNamespaces`，供 Resolver 解析 `json_parser::detail::X` 一类相对限定类型名。`using namespace detail::rapidxml;` 位于 `boost::property_tree::xml_parser` 内时，Extractor 按当前命名空间逐级补前缀，USE 目标解析为 `boost::property_tree::detail::rapidxml`，不再误兜底为外部 `detail::rapidxml`。前导 `::`（`using namespace ::ns;`）是全局作用域限定，不进入 QN，目标统一为 `ns`。
- 底层类型绑定写入 `cpp.type.underlying_with_qn`（`constants.TypeUnderlyingWithQN`）。

### 6.4 外部符号兜底

未命中源码符号库时：

- 基本类型（`int`/`double`/`size_t`/… 及 `auto`）→ 产 `PRIMITIVE` 元素。
- 模板类型变量（单大写字母 `T`/`E`/`S`/`K`/`V`）→ 不产外部元素。
- 其余 → 外部符号，`NamespaceQN` 按 `::` 拆分取前缀，无 `::` 归 `<external>`。
  `x/cpp/helper.NewExternalElement` 委托 `model.NewExternalElementSep(..., "::")`，与 Java 共用同一构造逻辑。
- **已解析 QN 优先**：Binder 已给出限定 QN（如 `caffe::Datum`）但源码集内无定义时，外部兜底保留该 QN；不能用原始短名（`Datum`）重新解析，否则会丢掉命名空间。
- using 目标不在源码内时，`lookupTypeAt` 直接返回目标限定名的外部符号，**不回退全局短名**（避免命中其它文件的同名类型）。
- `using std::map;` 等外部 `using` 目标无源码种类信息，无法区分类型与函数，统一按外部 `FUNCTION` 兜底（`using std::isnan;` 等真函数恰好正确）；QN 与 USE 依赖边正确，目标 Kind 为已知边界。

## 7. 能力边界与统一口径

本章是文档的**基线**：§7.1 固定所有跨阶段语义口径（实现与该口径不一致即为缺陷），§7.2 是唯一的 Gap 清单（已按影响排优先级），§7.3 是路标。

### 7.1 统一口径（语义约定）

以下口径贯穿 Parser → Collector → Binder → Extractor → Linker → Resolver，任何阶段的实现都必须遵守：

| # | 口径 | 约定 |
|---|---|---|
| S1 | **元素身份** | `QN\|Kind\|Path` 三元组唯一。同文件同 `QN+Kind` 幂等去重；声明/定义（不同 Kind）与跨文件同名定义共存。`$N` 只用于**同文件同 Kind 同名词法作用域**的消歧，不进入查找键的语义层（查找端按作用域链定位，不靠后缀匹配）。namespace 可重开，同名重开归一为同一 QN、不参与 `$N` |
| S2 | **声明/定义双元素** | 声明（FunctionDecl/MethodDecl/Variable 声明端）与定义（Function/Method/Variable）共享同一 QN、以 Kind 区分；全局索引「定义优先」，纯声明可回填；ImplLink 方向恒为定义 → 声明 |
| S3 | **结构归属 vs 动作归属** | 结构关系（CONTAIN/PARAMETER 等）按**词法作用域**；动作关系（ASSIGN/USE/CALL 等）的 Source 取**最内层可执行元素**。二者刻意不同（§3.4），「变量挂 `block$N`」与「其初始化动作归属函数」并不矛盾 |
| S4 | **读写语义** | `USE` = 读取，`ASSIGN` = 写入。赋值左值（`assignment_expression.left`）只产 ASSIGN、不产 USE；复合赋值由 ASSIGN 的 `cpp.rel.assign_operator` 记录。声明点（形参、`for` 循环变量、结构化绑定、`range-for` declarator）不产指向自身的 USE |
| S5 | **类型解析顺序** | 非限定类型先沿**词法作用域链**上溯（含 owner 作用域），再查文件内短名，最后查全局短名（仅唯一候选时使用）；限定名先精确匹配，相对限定名按文件内 namespace 补全；成员查找沿继承链递归。接收者类型未知时**不回退**非限定查找（避免同名误命中）。模板类型参数作限定接收者（`D::Desc()`）视为未知类型，不产 CALL；函数内局部类型（`EnclosingQN` 含 `(`）不参与文件内/跨文件短名回退 |
| S6 | **链式接收者** | `f()->g()` / `a.b.c` / `this->f()` 递归传播接收者类型；`auto` 变量可从初始化器推导（含 lambda 尾置返回类型、容器别名 `underlying` 模板实参、range-for 容器元素类型）；外部类型的方法返回类型无源码符号时链在此断开并退回短名兜底（已知边界，见 §7.2）。接收者是变量/字段但类型未知时，成员调用不拼成 `var::method` 幻影外部符号 |
| S7 | **外部符号兜底** | 基本类型 → PRIMITIVE；单大写字母模板变量 → 不产外部元素；其余 → 外部符号（`NamespaceQN` 按 `::` 取前缀，无 `::` 归 `<external>`）。外部符号只承载「类型归属」，不猜测其成员返回类型 |
| S8 | **条件编译** | 不做宏环境求解；元素按「投影树 + 原始树 + 回补树」合并覆盖全部分支，动作关系遍历全部树并按 `(RelType, StartByte, EndByte)` 去重；`#if 0` 死区不入图、不打 `cpp.condition`；其余分支按「多收」原则保留 |
| S9 | **QN 形态** | 分隔符 `::`；函数 QN 含参数类型列表与 cv/ref 限定符；模板实参剥离；匿名 namespace 记 `$anon`；FILE QN == Path（正斜杠）。类型 QN 统一剥除前导 `::`（`::std::string` 与 `std::string` 为同一外部符号）；依赖模板类型（`Context::template partial<N-1>`）无具体 QN，不产外部类型/ TYPE_ARG。宏归一化按原始字节取文本残留的畸形类型名（如 `X)` / `X)*`）不是合法 `::` 分隔标识符，按「未知类型」拒绝，不臆造外部类型 QN。完整契约见 [qn-format.md](../qn-format.md) |
| S10 | **降噪** | LevelBalanced 过滤指向外部符号的动作关系；ImplLink 恒保留；LevelRaw 直通。审计「是否提取到」必须用 LevelRaw 探针，不能用 LevelBalanced 的缺失反推 |

### 7.2 能力边界总表（唯一 Gap 清单，按影响排序）

优先级定义：**P1** = 影响依赖图正确性或覆盖度（可能漏边/错边）；**P2** = 影响精度但可解释（局部退化、语义缺失）；**P3** = 低影响 / 已接受的代价。

| 优先级 | 阶段 | 边界 | 现象与影响 | 状态 / 路标 |
|---|---|---|---|---|
| P1 | Parser | **宏体不展开** | `#define` 只收集宏名/宏体/形参/可变参数标记；宏**使用**已链接为 `USE → MACRO`，但宏体展开后产生的类型/调用语义仍不可追踪（如 `#define NEW(T) new T()` 的构造不可见） | 既定边界（不做完整预处理）。路标 Phase 1：可选做简单对象宏/函数宏的有限展开 |
| P1 | Parser | **原始树含 ERROR 时降级** | 原始树有 `ERROR` 时无法作全分支树，退回逐分支投影；嵌套条件组合仍可能漏元素（实测 caffe 14 / protobuf 35 文件受影响） | 已知代价。路标 Phase 1：错误恢复容错（局部重解析 / 分支枚举补全） |
| P1 | Binder / 索引 | **无 include 可见性（per-TU）** | 别名/类型查找全局生效，不检查 `#include` 关系；跨 TU 同名符号可能互相可见。与 §2.3.2 同源，属索引层设计边界 | 已知边界。路标 Phase 1：按 include 图裁剪可见性（先做头文件→源文件的直接可见集） |
| P1 | Resolver | **依赖类型不跨文件绑定** | 模板形参及其别名（`A`/`Dtype`/`Allocator`、`using B = A`、`shared_ptr<Dtype>`、`typename Dtype::type`）实际类型未知，类型查找一律返回 nil，绝不跨文件命中同名真实类型/别名；其上派生出的 CALL/USE/CAST/TYPE_ARG/PARAMETER/RETURN 不产关系（目标不可静态确定），但方法/函数本身（如 `get()`）仍正常解析 | 既定口径，非缺陷 |
| P1 | Resolver | **不合成幻影外部符号** | 源码类型（类型链内无外部类型）缺成员时不产外部方法/函数；`this->m`/`(*this).m`、表达式接收者（`arr[0].m`、`a.b.c`）与依赖别名接收者不退化为裸名或 `this::m`；接收者为未声明的裸标识符（`zz.m()`）仍按外部 `zz::m` 保留；继承自外部基类（`struct E : std::vector<int>`）的方法仍保留为外部方法（收紧不误伤） | 既定口径，非缺陷 |
| P3 | Resolver | **外部类型链式部分恢复** | 外部类型方法已按内置返回类型表恢复部分链式传播（`s.substr(1).append()` → `std::string::append`）；表中未收录的方法（如容器 `at()`/`begin()` 返回元素或迭代器）仍断开退回短名 | 已知边界。路标 Phase 1：按需扩充返回类型表 |
| P3 | Collector | **模板实例化仍共用元素** | `Box<int>` 与 `Box<double>` 共用 `Box` 元素，QN 剥离模板实参；实例化实参记 `cpp.template.args` 供度量，不拆元素。同一规则作用于参数签名：`f(vector<A>)` 与 `f(vector<B>)` 归一为 `f(vector)` 而合并（`collector/cpp/param/signature.cpp` 锁定 `Blob<Dtype>*`→`Blob*`） | 既定边界 |
| P3 | Collector | **模板特化不单独建模** | 显式/偏特化与主模板同 QN、成员并入主模板（不产 `$N`）；主模板聚合 `cpp.template.specializations`，特化成员记 `is_specialization` + `specialization_args` 以区分归属 | 既定边界 |
| P3 | Resolver | **auto/decltype 推导边界** | 从变量初始化表达式推导占位符声明类型（`auto s = make()` → `Svc`）；覆盖 lambda 尾置返回类型、容器别名 `underlying` 模板实参与 range-for 容器元素类型。无初始化器、从外部模板函数（如 `duration_cast`）返回、推导失败或 `decltype(expr)` 无对应初始化器时回退短名查找 | 已知边界 |
| P3 | Parser | **多遍解析成本** | 原始树有 ERROR 的文件仍需解析 N+1 遍；极端头文件（单文件 23 分支）耗时线性放大（raw 无 ERROR 时已跳过） | 已接受。路标 Phase 3：按需分支枚举 |
| P3 | Parser | **字符串实参测试宏** | doctest `TEST_CASE("...") { ... }` 的宏体仍为文件级块，内部 lambda/局部变量无容器；仅「首参为标识符」的 `TEST`/`TEST_F`/`TEST_P` 可安全改写 | 已知限制。路标 Phase 3：以字符串实参生成稳定函数名并保留字节映射 |
| P3 | Collector | **`= default` / `= delete`** | 无函数体，Kind 保持定义语义（Method），额外记 `cpp.is_declaration=true`，并分别记 `is_defaulted` / `is_deleted` | 既定口径，非缺陷 |
| P3 | Collector | **函数指针变量** | `int (*fp)(int)` 识别为变量（非函数声明），参数类型记 `(*)`；成员函数指针 `int (Svc::*pm)(void)` 名取 `pm`，`decl_type` 记完整形态 | 既定口径，非缺陷 |
| P3 | Collector | **预处理指令位置** | `#include` 出现在任意位置（含条件分支内）均收集为文件级 Import，不区分包含位置 | 既定口径 |
| P3 | Collector | **多继承 virtual 语义** | 多基类各产一条 EXTEND；`cpp.class.superclass` 存基类名，`cpp.class.base_specs` 存原文（含 `virtual`/访问级别）；EXTEND 本身不区分 virtual 继承 | 既定口径 |
| P3 | Collector | **匿名 namespace 跨 TU** | 记名 `$anon`，不与外部链接语义区分；同文件重开归一，跨文件各 TU 共享 QN 的解析歧义见 §2.3.2 | 既定口径 |
| P3 | Collector | **`extern "C"` / inline namespace** | 元素照常收集，记 `cpp.linkage="C"` / `cpp.namespace.is_inline=true`；不做 C/C++ 链接名改写 | 既定口径 |
| P3 | Collector | **头文件重复包含** | 无 include guard 求解；同一头文件被多个源 include 时各产一条 Import | 既定口径 |
| P3 | Linker | **链接规范不参与签名** | `extern "C"` 与 C++ 链接、匿名 namespace 内部链接的同名同参函数按签名合并；同一程序内混用属 ODR 违规，极罕见 | 已知边界 |
| P3 | Extractor | **`$N` 元素增量** | 原始树补齐多分支同名符号时产生 `$N` 变体（实测 caffe +16、cpp-httplib +2，其余 0）；属真实多分支定义 | 已接受 |
| P3 | Parser | **显式运算符调用** | `p.operator->()`、`this->operator++()` 等显式运算符语法不在 tree-sitter-cpp 的表达式语法内，调用所在文件会记 `tree-sitter ERROR` warning；该调用点不产 CALL/USE，但类内运算符声明/定义仍正常建模 | 已知边界 |
| P3 | Parser | **Objective-C 语法** | `@interface`/`@end`/`- (void)foo;` 等 Objective-C 扩展不在 tree-sitter-cpp 语法内；且 `.mm`/`.m` 不在扫描扩展名列表中（仅 `.c/.h/.cc/.cpp/.cxx/.hpp/.hh/.hxx/.inl/.ipp/.tpp`），正常不会进入分析。仅在 `.h` 中混写 Objective-C 时记为边界 | 已知边界 |
| P3 | Resolver | **可调用对象 / 函数指针调用边界** | `obj(args)` 解析到声明类型的 `operator()`；函数指针变量 `fp(args)` 按初始化器绑定的函数解析（`= foo` / `= &foo`），后续赋值重绑定与成员函数指针调用不追踪；**函数指针字段** `ptr->fn(args)` 解析到同名方法槽（`Kind=METHOD`，带 `cpp.call.is_indirect=true`），不指向 FIELD；下标取出函数指针后的间接调用（`fns[i](x)`、`map[k](x)`）无静态目标，不产 CALL（不拼空名幻影）；`(*f())()` 这类「调用结果指针解引用后调用」的间接调用不产 CALL，只保留内层 `f()` 的 CALL（不重复记为对 `f` 的调用） | 已知边界 |

> 说明：表中「既定口径/已知边界」是**有意为之**的取舍，不是待办；「未实现/待修/路标」才是后续优化对象。审计时若发现实现与 §7.1 口径不一致，按缺陷处理；若与 §7.2 描述一致，按边界接受。

### 7.3 路标规划（Roadmap）

按「正确性/覆盖 → 精度 → 打磨」推进。每阶段完成后须：更新 §7.2 状态、重生成 golden、审计新增/变更关系可归因。

| 阶段 | 目标 | 条目 | 验收 |
|---|---|---|---|
| **Phase 1（P1：正确性与覆盖）** | 消除可能漏边/错边的系统性边界 | 原始树 ERROR 容错；include 可见性（per-TU 直接可见集）；外部返回类型表（已完成常见字符串方法，容器待扩充） | LevelRaw 探针在六项目上无新增悬空/错边；golden 差异逐行可归因 |
| **Phase 2（P2：精度）** | 提升类型/调用解析精度 | 已完成（2026-11-30）：模板实例化/特化元数据；auto/decltype 初始化表达式推导 | 对应专项测试 + golden 增量可解释 |
| **Phase 3（P3：打磨）** | 降低成本与边角限制 | 多遍解析按需化；字符串实参测试宏；其他 P3 条目按需 | 性能不回归、行为不变 |

> 路标不是承诺排期，而是**优化方向与优先级基线**。新增 Gap 必须先归入 §7.2 并定级，再决定是否进入当前阶段。

## 8. 与 SPI 契约的对应

| SPI | C/C++ 实现 | 说明 |
|---|---|---|
| Parser / ParserFactory | `x/cpp/cpp_parser.go` | 按扩展名选 grammar（`languageForPath`） |
| Collector | `x/cpp/collector/` | Step 0–6 收集 + 条件栈 + 匿名 struct 承载 + 元数据增强 + 展示字段填充 |
| Binder | `x/cpp/binder/` | raw 类型 → QN，typedef 别名链按作用域展开，多词基本类型识别 |
| Extractor | `x/cpp/extractor/` | 结构 + 动作 + Capture 派生 |
| Linker | `x/cpp/linker/` | Contain 拓扑 + ImplLink 签名配对 |
| NoiseFilter | `x/cpp/noise_filter/` | 复用 `core.DefaultNoiseFilter` 三态；ImplLink 恒保留 |
| SymbolResolver | `x/cpp/symbol_resolver/` | 两段式：段 1 `normalize` 归一化为 `expr` + 段 2 `resolveExpr` 作用域链/继承链查找 + 链式接收者类型传播 |
| SymbolBuilder | `x/cpp/symbol_builder/` | QN 用 `::` 拼接 |
| FileContext | `x/cpp/context/` | 内嵌 `core.BaseFileContext` + 实现 `cppctx.NamespaceAware`（`Namespaces()`）、`cppctx.UsingAware`（using 声明/命名空间别名/using namespace）+ `ActionRoots()`（主树/原始树/回补树 + 死区） |
| GlobalContext | `x/cpp/context/` | 内嵌 `core.BaseGlobalContext`；NAMESPACE 由 Collector 建元素；全量索引 `QN\|Kind\|Path`、主索引裸 QN 定义优先、重载索引收 Function 族 |

## 9. 测试现状

- 三层测试 + e2e 黄金回归集，全部位于 `x/cpp/test/`。
- 测试文件按语言归属拆分：`*_base_test.go`（C/C++ 共享）、`*_c_test.go`（C 独有）、`*_cpp_test.go`（C++ 独有）；共享断言集中在 `assert_helper.go`。
- e2e 基线：`x/cpp/testdata/e2e/baseline.golden.jsonl`（LevelBalanced；计数以快照为准）。元素与关系条目均含 `Path`，元素去重键为 `QN|Kind|Path`，跨文件同 QN 不再互相覆盖；关系层在快照渲染时去除完全相同的行（同一 QN 的声明/定义会产生同序列化结果的结构关系），动作关系因 `Location` 不同保留多位置产出。
- 元素覆盖（基线实测）：FILE 140 / NAMESPACE 106 / CLASS 34 / STRUCT 180 / ENUM 31 / ENUM_CONSTANT 67 / TYPE 61 / MACRO 60 / FIELD 244 / FUNCTION 203 / FUNCTION_DECL 86 / METHOD 91 / METHOD_DECL 112 / VARIABLE 571 / SCOPE_BLOCK 39 / LAMBDA 28。
- 关系覆盖（基线实测）：CONTAIN 2282 / USE 411 / ASSIGN 237 / TYPE_ARG 161 / CALL 116 / IMPL_LINK 93 / PARAMETER 88 / IMPORT 50 / RETURN 48 / EXTEND 29 / CAPTURE 24 / CAST 15 / CREATE 9 / THROW 7 / OVERRIDE 3 / FRIEND 2。
- 基线（LevelBalanced）中 PARAMETER/RETURN 大幅减少，是因为当前样例的参数/返回类型多为基本类型（`int`/`void`），被外部符号降噪过滤；CONTAIN/USE/ASSIGN 等指向源码符号的关系不受影响。
- 测试用例：
  | 测试 | 覆盖 |
  |---|---|
  | `TestCollectorC` | C 函数/声明/结构体/枚举/typedef/宏/全局与局部变量/匿名 struct 承载 |
  | `TestCollectorCBase` | 基准元素：文件/函数+原型/全局变量/结构体/枚举/typedef/宏 |
  | `TestCollectorCFunc` | 函数族：`(void)`/`()`/可变参数/static/inline/递归/函数指针返回/数组指针返回 |
  | `TestCollectorCDeclDef` | 同文件声明+定义共享 QN、前向声明覆盖、extern 声明+定义、头文件原型 |
  | `TestCollectorCStruct` | 具名/嵌套/位域/匿名 union 成员/匿名 struct 多声明器/union |
  | `TestCollectorCEnum` | 具名/显式值/匿名常量挂文件级/前向声明/枚举类型变量 |
  | `TestCollectorCTypedef` | 基础/指针/数组/函数指针别名、多声明器、链式、匿名 struct 承载 |
  | `TestCollectorCMacro` | 对象宏/函数式宏/空宏/多行宏/条件分支同名宏 |
  | `TestCollectorCVariable` | 全局/static/const/局部/块作用域/多声明器/混合声明器 |
  | `TestCollectorCParam` | 具名/无名指针/多级指针/数组/函数指针/const/struct+enum 关键字 |
  | `TestCollectorCConditional` | `#ifdef`/`#ifndef`/`#if`/`#elif`/`#else`/嵌套分支标注 |
  | `TestCollectorCEdge` | 类型引用负例/块内重名/重载式命名/无名指针参数/嵌套结构体 |
  | `TestCollectorCpp` | namespace/class/继承/模板/纯虚/访问级别/enum class/类外定义 |
  | `TestCollectorCppBase` | 基准元素：16 种 ElementKind 冒烟（File/Namespace/Class/Struct/Enum/EnumConstant/Function/FunctionDecl/Method/MethodDecl/Field/Type/Variable/Macro/Lambda/ScopeBlock） |
  | `TestCollectorCppNamespace` | 嵌套 namespace / C++17 `a::b` / inline / 匿名 `$anon` / alias（含嵌套目标 `alias_ns = outer::middle`）/ using / 重开归一（`reopen_ns` 无 `$2`） |
  | `TestCollectorCppModule` | C++20 `export module` 记 File Mores（模块名/export/全局片段/私有片段）、`import` 不产伪 VARIABLE |
  | `TestCollectorCppLinkage` | `extern "C"` 元素记 `cpp.linkage`、`inline namespace` 记 `cpp.namespace.is_inline` |
  | `TestCollectorCppDeclDef` | 同文件声明+定义、头文件原型、前向声明覆盖、类外定义、extern 声明+定义、只声明不定义、原型形参不下钻；enum 前向声明带 `cpp.enum.is_declaration` |
  | `TestCollectorCppDeclType` | 完整声明类型 `decl_type`：指针/引用/const/数组/函数指针/多声明器/形参/字段；类外定义 `T S::x = ...` 剔除限定作用域（`int* S::p` → `int*`）；`raw_type` 仍为基类型；函数指针字段带 `cpp.field.is_function_pointer`/`cpp.field.signature` 并产同名方法槽 |
  | `TestCollectorCppReturnDeclType` | 完整返回类型 `return_decl_type`：`int*` / `const char*` / `S&` / `S&&` / `const S&` / 转换运算符 `operator S&`、`operator S*` / `operator=`；`return_type` 仍为基类型 |
  | `TestCollectorCppClass` | 访问级别、嵌套 class/struct/enum、friend、static/const/mutable 成员、final、抽象类、类内/模板前向声明 |
  | `TestCollectorCppCtorDtor` | 默认/带参/explicit/拷贝/移动/双参构造、析构、`= default`/`= delete`、委托构造、成员初始化列表、类外析构定义带模板实参（`Boxed<T>::~Boxed<T>()`） |
  | `TestCollectorCppOperator` | 算术/比较/赋值/下标/调用/自增自减/转换运算符/内存分配/逻辑位运算、成员与非成员；仅靠 const 区分的重载（`operator[](int)` / `operator[](int) const`）分别收集；转换目标记为返回类型 |
  | `TestCollectorCppOperatorOutOfLine` | 类外定义的字面运算符 `Holder::operator new` / `Holder::operator delete` 与 `Holder::operator=`：按 scope + name 结构化拼接，保留字面运算符分隔空格 |
  | `TestCollectorCppTemplate` | 类/函数模板、可变参数、默认模板参数、全特化/偏特化（QN 剥离实参，主模板聚合 `cpp.template.specializations`，特化成员记 `is_specialization`/`specialization_args`）、变量/字段实例化实参 `cpp.template.args`、别名模板、concept、显式实例化（`template_instantiation` 不产元素/形参） |
  | `TestCollectorCppInherit` | 单/多继承、virtual 继承、菱形、private/protected 继承、override/final；断言 `cpp.class.superclass`（纯基类名）与 `cpp.class.base_specs`（含 virtual/access 原文）、`cpp.class.is_final`、`cpp.function.is_override`/`is_final` |
  | `TestCollectorCppEnum` | 普通 enum / enum class / 指定底层类型 / 前向声明 / 匿名 enum / 显式值；断言 `cpp.enum.underlying`（unsigned char / short / int）与 `cpp.enum_constant.value`（0 / 255 / -1 / `1 << 0` / `F_READ \| F_WRITE`） |
  | `TestCollectorCppTypedefUsing` | typedef 基础/指针/引用/数组/函数指针/多声明器/链式、using、别名模板、匿名 struct 承载、具名 tag 与 typedef 同名共存 |
  | `TestCollectorCppVariable` | 全局/static/const/constexpr/thread_local/extern/alignas、auto、引用/右值引用、指针、数组、结构化绑定、多声明器；断言 `is_constexpr`/`is_thread_local`/`alignas` |
  | `TestCollectorCppFunction` | 自由函数、可变参数、noexcept、constexpr、尾置返回（语义返回类型取 `->` 后类型，非 `auto`）、默认实参（形参仍收集为 Variable）、重载组、static/inline、extern "C" |
  | `TestCollectorCppParam` | 值/指针/多级指针/左值引用/右值引用/const/数组/函数指针/默认值/可变参数/无名参数 |
  | `TestCollectorCppLambda` | 无捕获/值捕获/引用捕获/全捕获、generic、mutable、嵌套、作字段/实参/返回值；断言 `cpp.lambda.captures`/`capture_default`/`is_mutable`/`is_generic`/`is_variadic`、`cpp.field.lambda_qn`；参数包形参 `auto&&... xs` 收集为 Variable |
  | `TestCollectorCppScope` | 裸 block / if / else / for / range-for / while / do / switch case / try-catch / 嵌套 block / 块内重名 / 局部类型 |
  | `TestCollectorCppMacro` | 对象宏/函数式宏/可变参数宏/多行宏（含宏体内块注释）/空宏/字符串化/连接/条件分支同名宏/#undef；断言 `cpp.macro.parameters`（x / a,b / fmt）与 `cpp.macro.is_variadic`，宏体注释后的续行仍属宏体 |
  | `TestCollectorCppConditional` | `#if`/`#ifdef`/`#ifndef`/`#elif`/`#else`/嵌套取最内层/`#pragma` |
  | `TestConditionalNestedActions` | 嵌套 4 组合分支：4 个函数各产 1 条 CALL（原始树补齐） |
  | `TestConditionalNestedConditions` | 嵌套 4 组合的 `cpp.condition` 标签（`#ifdef INNER` / `#else`） |
  | `TestConditionalDeadZone` | `#if 0` 死区：`dead_fn()` 及 `dead_call` 关系不入图 |
  | `TestConditionalDeadElseKeepsLiveBranch` | `#if 0 ... #else`：`#else` 活跃分支的 `live_branch()` 与调用保留，`#if` 死分支不入图 |
  | `TestConditionalDeadZoneSpan` | 跨死区 ERROR 节点：死区判定须完全包含，`#endif` 后代码不得被吞 |
  | `TestConditionalNoDuplicateActions` | 多树遍历去重：`g()` 内 CALL 恰为 2 条，全局无重复关系 |
  | `TestCollectorCppEdge` | 重名消歧、匿名 struct/union 承载、类型引用负例、前向声明、空 struct/函数、无名参数 |
  | `TestCollectorConditional` | 条件编译分支标注 |
  | `TestExtractorStructural` | Import/Contain/Extend/Parameter/Return/TypeArg（基础样例） |
  | `TestExtractorActions` | Call/Assign/Use/Cast（基础样例） |
  | `TestExtractorImplLink` | 跨文件签名配对、static 不配对、类外定义配对（基础样例） |
  | `TestExtractorContainNamespace` | namespace 层级拓扑 |
  | `TestExtractorCppStructural` | 全形态：Import（项目内/系统/嵌套路径）、Contain（File/Namespace/类/函数 + 去重）、Extend（单/多继承 + 嵌套基类 `Holder<int>::Callback` 不被截断为 `Holder`）、Parameter/Return（源码类型 + void 不产）、TypeArg（字段/局部/全局 + 模板实参 + 基本类型不产）、Override（派生方法 → 嵌套基类方法） |
  | `TestExtractorCppCondDupDefinition` | 条件编译两分支对同一类外方法各定义一次：两分支顶层动作关系（CALL/ASSIGN）都产出，结构性 PARAMETER 不随重复定义条目翻倍 |
  | `TestBaseClassNameNested` | 基类名归一化 `BaseClassName`：`Params<Dtype>` → `Params`、`Holder<int>::Callback` → `Holder::Callback`、`Outer<T>::Inner<U>` → `Outer::Inner` |
  | `TestExtractorCppActions` | 全形态：Call（自由/重载/命名空间限定/成员/指针成员/静态/const/operator()）、Create+构造器 CALL（含尾部默认形参 `new TailCtor(1)` → `TailCtor(int,int)`、单参数 vexing `SingleThing single(mvp_count)`）、Cast（C 风格 + 四种显式转换 + (void) 抑制 + 成员函数指针类型转换不产幻影 CALL）、Assign（初始化/赋值/字段/复合 + Mores）、Use（字段/变量/类内默认成员初始化值）、Throw（new/T(...)/var 三形态） |
  | `TestExtractorCppCapture` | 值捕获/引用捕获/全捕获/嵌套 lambda/赋值推导/无捕获不产/lambda 内部变量不捕获/去重 |
  | `TestExtractorCppImplLink` | 1 头多源、签名、类外定义、static 不配对、只声明不配对、类内 inline 不配对 |
  | `TestExtractorCppFriend` | `friend class` / `friend` 函数 → FRIEND 关系（宿主类 → 友元类型/函数） |
  | `TestExtractorCppModule` | C++20 模块导入合成 IMPORT（`cpp.rel.import.is_module` / `is_export`） |
  | `TestExtractorCppNamespaceAliasType` | 命名空间别名前缀参与类型解析（`alias_ns::inner::Deep` → `outer::middle::inner::Deep`，TYPE_ARG + 成员 USE） |
  | `TestExtractorCppTypeArgScope` | 字段 TYPE_ARG 按使用位置作用域解析：嵌套同名类型 `Payload` 命中最近的 `Outer::Inner::Payload` |
  | `TestExtractorCppMacroUse` | 宏不展开，但函数式/对象式宏的使用链接为 `USE → MACRO`；函数式宏名裸用（无 `(`）不产 USE |
  | `TestExtractorCppOperatorOverload` | 成员二元运算符重载：`a + b` → `T::operator+`；内置类型运算不产 CALL |
  | `TestExtractorCppFreeOperator` | 自由函数二元运算符重载：`a + b` → `operator+(A, B)`（2 形参、形参类型近似匹配操作数） |
  | `TestExtractorCppStackCtorCall` | 栈对象构造 `T x(args)` / `T x{args}` → 构造器 CALL（按实参个数选重载） |
  | `TestExtractorCppDesignatedInit` | 指定初始化 `P p{.x=1}` → 字段 ASSIGN |
  | `TestExtractorCppUsingDecl` | `using ns::f;` / `using Base::m;` / `namespace na = ns;` → USE；限定名别名（`ns1::ns2`）指向源码命名空间，外部命名空间别名（`extns` / `boost::python`）兜底为外部 `NAMESPACE` |
  | `TestExtractorCppCallTemplateArg` | 调用表达式模板实参 → `TYPE_ARG Foo`：非限定 `make_shared<Foo>()`、限定 `std::make_shared<Foo>()`、成员模板 `box.put<Foo>()` 三种形态各 1 条 |
  | `TestExtractorCppImplLinkSignature` | ImplLink 签名规范化：typedef 别名 / struct tag / 数组↔指针 / 基本类型拼写 / const&指针重载区分 |
  | `TestExtractorCppImplLinkMultiDecl` | 同一函数多声明全部建 ImplLink |
  | `TestExtractorCppImplLinkStatic` | static 成员函数配对、static 自由函数不配对 |
  | `TestExtractorCppNestedNamespace` | C++17 嵌套 namespace 中间层级元素与边、无悬空 Namespace→File |
  | `TestExtractorCppOutOfLineFileRoot` | 类外/跨文件定义产 File→元素 边 |
  | `TestExtractorCppDelegatingCtor` | 委托构造 `Delegating() : Delegating(0)` 产 CALL → 同类构造器；普通成员初始化不误产 CALL |
  | `TestExtractorCppConversionOperator` | 转换运算符目标类型产 RETURN（源码类型/外部基本类型）；类外定义与类内声明共享带 cv 限定符 QN 并 ImplLink 配对 |
  | `TestLinkerCppTopology` | 文件/命名空间拓扑：File→顶层元素、Namespace→SubNamespace/File、类外定义文件根、类内成员非文件子节点 |
  | `TestLinkerCppOverride` | 派生方法 → 基类方法 OVERRIDE（virtual/override 标记、多级/多继承），非覆盖 final 方法不产 |
  | `TestLinkerCppOverrideForwardDecl` | 同 QN 前向声明位于定义文件之后时不遮蔽定义，OVERRIDE 仍产出 |
  | `TestLinkerCppImplLinkDirection` | ImplLink 方向定义→声明 |
  | `TestLinkerCppVariableImplLink` | extern 全局变量声明/定义建 ImplLink（定义 .cpp → 声明 .h） |
  | `TestLinkerCppVariableImplLinkElaborated` | 变量 ImplLink 签名归一化 elaborated-type：声明 `extern struct ElabNode v;` 与定义 `ElabNode v;` 仍配对 |
  | `TestLinkerCppImplLinkImplHeader` | 声明头末尾 include 实现头形态：方法与 extern 变量均建 ImplLink（定义 → 声明） |
  | `TestLinkerCppImplLinkSiblingHeaders` | 声明头与实现头由第三个头共同包含形态：同一 TU 判定下建 ImplLink |
  | `TestLinkerCppImplLinkVisibilityMatrix` | 同一 TU 可见性 + 签名归一矩阵：传递 include、尖括号后缀、共同包含者是 .cc、声明头间接包含实现头、extern "C"、嵌套/C++17 namespace、默认实参、const&/noexcept 成员、重载区分；负例：无包含不配、跨 TU 不交叉、同名不同类型不配；变量 typedef/基本类型等价拼写配对 |
  | `TestResolverCall` | 自由函数/成员/指针成员/静态/命名空间限定调用 |
  | `TestResolverCreate` | `new` 表达式 + 构造器 CALL |
  | `TestResolverUse` / `TestResolverAssign` | 变量/字段/枚举常量读写 |
  | `TestResolverCast` | C 风格强转 + `static_cast` |
  | `TestResolverFieldInitializer` | 构造器成员初始化列表 |
  | `TestResolverCapture` | Lambda 捕获 |
  | `TestResolverAnonymousTypedefField` | 匿名 struct 承载 typedef 的字段解析（`typedef struct{...} Point` 的 `p.x` 绑定到 `Point::x`） |
  | `TestResolverChain` | 链式接收者类型传播：`f()->g()` / `a.b.c` / `this->f()->g()` / 自由函数返回值 / 同名方法区分 |
  | `TestResolverCppForms` | 段 1 六种 exprForm：formIdent/formMember/formScoped/formCall/formNew/formCast |
  | `TestResolverCppOverload` | 按实参个数挑选重载（自由函数 + 成员方法，0/1/2 参） |
  | `TestResolverCppOverloadType` | 类型优先的重载选择：`int` / `const char*` / `std::string`、基类/派生类指针、1/2 参；声明+定义并列按定义优先；跨 TU `using std::string;` 的 `::string` 按调用点再解析；外部方法调用实参（`s.c_str()`）经内置返回类型表推断为 `const char*`；尾部默认形参（`t(const std::string&, int n = 0)` 以 1 实参调用）仍参与类型匹配；取地址实参 `t(&local)` 推断为 `int*` 命中 `t(int*)` 而非个数兜底 |
  | `TestResolverCppInherit` | 继承链查找：直接成员/一级基类/二级基类（菱形）/覆盖命中派生类 |
  | `TestResolverCppFwdDeclDef` | 同 QN 前向声明不遮蔽定义：`Derived::run` 的 `this->value()` 命中 `Base::value()`（前向声明在 derived.h、定义在 base.h） |
  | `TestResolverCppScope` | 相对限定名补全、短名作用域上溯、嵌套类成员、块内遮蔽 |
  | `TestResolverCppExternal` | 外部类型方法归属（`std::string::size`）、模板变量不产依赖、基本类型 PRIMITIVE、外部类型 NamespaceQN |
  | `TestCollectorCppDisplayFields` | 展示层三字段：namespace 层级、嵌套类型 TypeQN、自由函数无宿主、跨文件类外定义、File 三字段空 |
  | `TestCollectorCppDisplayFieldsEdge` | 展示层三字段边界：三层 namespace / C++17 嵌套 / inline / 匿名 / 重开归一、三层嵌套类型、union/enum、模板嵌套、typedef 与匿名承载、局部类型（方法内/自由函数/块/lambda/局部套局部）、跨文件类外定义（有/无 namespace 块）、纯 C、`extern "C"`、运算符、`= default` |
  | `TestCollectorCppDisplayFieldsInvariant` | 横切不变量（遍历全部 collector 样例 903 元素 / 42 文件）：File 三字段空、NamespaceQN 必为真实 namespace、EnclosingQN == ParentQN（namespace 侧剥离 `$N`）、TypeQN 必为具名类型（同 QN 跨 Kind 时按全部 Kind 判定）且是展示层 QN 的段边界前缀、TypeQN 不得是函数 QN |
  | `TestCollectorCppElementInventory` | 逐目录断言元素集合（Kind\|QN\|Path）与审计基线完全一致（23 组 906 元素），缺失或新增均失败 |
  | `TestCollectorCppCrossFileSameQN` | 跨文件同 QN+Kind 共存（`dup_files/a.cpp` 与 `b.cpp` 各定义 `main()`），全局索引按 Path 维度保留两者 |
  | `TestResolverCppLambdaVar` | lambda 变量调用、立即调用 lambda |
  | `TestResolverCppLocalTypeMember` | 函数内局部类型作接收者：成员调用/字段读取命中 `f()::Local::m`，不退化外部 `o::m` |
  | `TestResolverCppCast` | C 风格 + static/dynamic/const/reinterpret_cast、`(void)` 抑制、模板参数 `Dtype` 遮蔽同名全局 typedef（`(Dtype)x` 解析为 nil）、局部变量遮蔽同名类型（`(n) + x` 解析为 nil） |
  | `TestResolverCppThrow` | throw new T / throw T(...) / throw var |
  | `TestResolverCppScopedType` | 同名类型按使用作用域解析（`B` 内 `Foo` 命中 `B::Foo`，EXTEND/CREATE/CAST/THROW） |
  | `TestResolverCppThisPtr` | `this->` 按宿主类型与继承链解析（类内/类外定义，命中 `Base::*` 而非同名 `X::*`） |
  | `TestResolverCppUnknownReceiver` | 接收者类型未知时不回退非限定查找（`zz.freeFn`/`zz.baseField` 不误命中） |
  | `TestResolverCppFieldShadowsFunction` | 宿主类字段遮蔽命名空间同名函数：`std::function` 字段调用不产 CALL，成员方法正常命中 |
  | `TestResolverCppReturnExternalChain` | 返回类型链式调用：外部返回类型归属外部类型，源码内返回类型仍优先 |
  | `TestResolverCppUsingAlias` | using 声明 / 命名空间别名参与解析（函数/变量/类型 + `na::f()`） |
  | `TestResolverCppUsingNamespace` | `using namespace` 参与限定名解析（`db::DB`→`caffe::db::DB`）+ `boost::scoped_ptr` 解包 |
  | `TestResolverCppNamespaceReceiver` | 命名空间接收者只在目标命名空间子树内查找；限定名构造器兜底按完整 QN 查类型（`using std::set/string;` 不命中其它命名空间同名方法/类型）；智能指针解包后的内层类型同样按 using 解析（`p->c_str()` → `std::string::c_str`） |
  | `TestResolverCppMemberTypeFallback` | 接收者未知的成员访问不回退按成员名查类型 |
  | `TestResolverCppGlobalFallbackArgCount` | 文件/全局短名回退按实参个数挑选重载 |
  | `TestResolverCppBoundaryForms` | 函数指针变量/成员函数指针/delete/虚派发/智能指针解包/auto 推导；函数指针字段调用目标为方法槽（`Kind=METHOD`）且带 `cpp.call.is_indirect` |
  | `TestResolverCppSmartPtr` | 智能指针/optional 解包：`p->run()` 命中内层 `Svc::run`；`p.reset()`/`p.get()`/`p.use_count()`（`.`）命中包装类型 `std::shared_ptr::*`，不解包到 `Svc`；下标元素 `v[0]->run()` 解包、`v[0].reset()` 不解包 |
  | `TestResolverCppExternalChain` | 外部类型链式调用：`s.substr(1).append()` 经内置返回类型表归属 `std::string::append` |
  | `TestResolverCppCondReceiver` | 三元条件表达式接收者：`(pick ? a : b)->value()` / `->data()` 按分支类型解析到 `Box::value` / `Box::data` |
  | `TestResolverCppFuncPtrCall` | 函数指针变量调用：`fp(args)` 按初始化器 `= foo` / `= &foo` 解析到目标函数 |
  | `TestResolverCppQualifiedCallNotShadowedByLocal` | 限定调用 `std::max(...)` 不受局部同名变量 `max`/`min` 遮蔽，仍解析为外部 `std::max` |
  | `TestResolverCppAutoDeduce` | auto/decltype 占位符从初始化表达式推导：`auto s = make()` / `auto* p = new Svc()` 的成员调用归属源码类型 |
  | `TestBinderCppFunctionPointerAlias` | 函数指针别名不退化：`typedef void (*cb_t)(int)` 的别名自身即类型，变量 `type_with_qn` 指向别名 |
  | `TestBinderCppFieldTypeAlias` | 字段 typedef 别名保留：`type_with_qn` 展开为 `int`，`cpp.field.type_alias` 保留 `dt_count` |
  | `TestResolverCppLocalVariableShadowsFunction` | 局部 lambda 变量遮蔽同名函数：`f()` 命中局部 Lambda，不回退其它文件的 `f(Color)` |
  | `TestBinderCppConceptNotAlias` | concept 不进别名表、不产 `underlying_with_qn`；同名类型引用不被约束表达式污染 |
  | `TestBinderCppAliasScope` | 嵌套类同名别名遮蔽、跨文件同名 typedef 各按本文件展开、模板别名退化保留自身 QN |
  | `TestBinderCppMultiWordPrimitive` | 多词基本类型（`unsigned long long` 等）识别为 PRIMITIVE，`volatile` 剥离 |
  | `TestBinderCppTemplateParamNoAlias` | 模板类型参数（`Dtype` 等多字符名）不绑定同名 typedef，`*_with_qn` 保留裸名 |
  | `TestBinderCppTransitiveUsing` | 传递 include 的命名空间感知 using（`using std::string;` 位于 `namespace caffe`）参与类型解析 |
  | `TestBinderCppGlobalUsing` | 前导 `::` 的 using 声明（`using ::google::protobuf::Message;`）正确注册短名，裸名不退化命中其它文件的同名类型 |

- 包级单元测试（不依赖完整流水线）：
  - `x/cpp/cpp_parser_test.go`：`TestParseFileNormalizesCRLF`（CRLF/LF 归一）、`TestParseFileRecoversShiftMacroCall`（「裸调用 + 换行 + `<<`」歧义恢复，且源码/行号不变）、`TestParseFileRecoversDtorTemplateArgs`（类外析构定义带模板实参恢复，且源码不变）。
  - `core/global_context_test.go`：`TestGlobalContextCrossFileSameQN`（跨文件同 QN+Kind 共存）、`TestGlobalContextSameFileSameQN`（同文件同键幂等）、`TestGlobalContextDeclDefSameFile`（声明/定义同键时定义覆盖）。
  - `x/cpp/collector/normalize_test.go`：`TestNormalizeQualifiedCRLF`（剥 `\r`）、`TestNormalizeQualifiedLeadingGlobal`（剥前导 `::`）。
  - `x/cpp/preproc/projector_test.go`：投影/宏归一化各形态（类型注解宏、返回类型宏、语句宏、测试宏含跨行实参、函数式宏作类型名、operator/尾随宏等）；`TestNormalizeMacroComments`（宏体内块注释等长置空、保留续行与行结构，宏外注释不受影响）；原始字符串内的 `#if 0` 不被识别为指令（B2，含自定义分隔符）。
  - `x/cpp/test/preproc/platform_fixups_test.go`：`TestPlatformSyntaxFixupsMatrix` 穷举平台/编译器扩展形态（命名可变参数、调用约定、内联汇编、语句前缀宏、类型实参宏、属性宏、token-paste 类型宏、前导逗号、Windows SAL 标注、Emscripten `EM_JS`/`EM_ASM*`、`va_arg`、CUDA/OpenCL 限定符与 kernel 启动、`__launch_bounds__`/`__pragma`、`typeof`/`__typeof__`/`__uuidof`、GNU case 范围、MSVC/GNU 限定符别名，含模板/移位/case/标识符子串等负例）并断言等长与零 ERROR；`TestTypedefTokenPasteSyntheticIdent` 断言合成别名区间上报。`x/cpp/test/collector/collector_regression_test.go` 的 `TestCollectorCppTypedefTokenPasteAliasName`、`TestCollectorCppSalAnnotationsWinMain`、`TestCollectorCppEmscriptenJsMacros`、`TestCollectorCppCudaSyntax`、`TestCollectorCppBuiltinTypeExpr` 端到端验证元素名、底层类型与幻影变量。

## 10. 测试命令

```bash
go test ./x/cpp/...                                  # 全部 C/C++ 测试
go test ./x/cpp/test/e2e -run TestE2EGolden -update  # 刷新黄金基线
go run ./cmd/analyzer -lang cpp -path <dir> -out-dir <out>
go run ./cmd/analyzer -lang c   -path <dir> -out-dir <out>
```
