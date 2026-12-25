package resolver

import (
	"slices"
	"strings"

	"github.com/CodMac/arch-lens-dep-analyzer/core"
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/model"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/constants"
	"github.com/CodMac/arch-lens-dep-analyzer/x/java/helper"
)

// ChainResolver 沿拉平链逐段在符号库中推导目标符号。
// 维护 currType 供下一段解析；断链时优雅回退 lastGood。
type ChainResolver struct {
	gc core.GlobalContext
	fc core.FileContext

	// 泛型元素类型传播：方法返回类型中提取 List<Order> -> Order。
	genericElem map[string]string

	// 成员类型文本在具体接收者类型下的具体化结果（本次链解析内有效）：
	// 方法存返回类型、字段/变量存声明类型。如接收者 MappingContext<Source, Dest>
	// 上的 getDestination() 返回 D 具体化为 Dest，继承字段 T value 具体化为 Dest。
	// 以元素指针为键，只缓存不修改全局元素，避免污染其它调用点。
	specializedType map[*model.CodeElement]string

	// headTypeText 记录 HeadNewExpr/HeadCastExpr 的原始类型文本（含泛型实参），
	// 供首段在类型接收者上解析成员时建立类型实参环境（new Box<Dest>() / (Box<Dest>) o）。
	headTypeText string

	// instanceCtx 标记当前接收者为实例上下文（new 表达式 / this / super / 变量 / cast 后调用）。
	// 为 true 时，后续段在 Class/Interface/Enum 接收者上的方法/字段按实例调用解析
	//（isStatic=false），避免把 new Builder().name() 误判为静态访问。
	instanceCtx bool
}

// NewChainResolver 创建链式解析器。
func NewChainResolver(gc core.GlobalContext, fc core.FileContext) *ChainResolver {
	return &ChainResolver{
		gc:              gc,
		fc:              fc,
		genericElem:     make(map[string]string),
		specializedType: make(map[*model.CodeElement]string),
	}
}

// ResolveChain 从 Head 开始，沿链解析。
// relType 用于最终合拍性校正（Call/Use/Assign 等）。
func (cr *ChainResolver) ResolveChain(chain *ExpressionChain, relType model.DependencyType, argCount int, inferredTypes []string) *model.CodeElement {
	if chain == nil {
		return nil
	}

	// 0. 归一化「全限定类型接收者」：`java.nio.ByteBuffer.wrap(...)` 会被拉平成
	// Head(java) + [nio, ByteBuffer, wrap]，逐段在外部包名上解析会退化成
	// `java.wrap()`。把能解析为类型的最长前导 field 段折进头部，再继续解析成员。
	cr.foldQualifiedTypeHead(chain)

	// 1. 处理 Head，并据此初始化实例上下文。
	cr.instanceCtx = false
	cr.headTypeText = ""
	curr := cr.resolveHead(chain.Head, relType, argCount, inferredTypes, len(chain.Segments) > 0)
	if curr == nil {
		return nil
	}
	// HeadClassLit 带后续段：Xxx.class.getName() 的段在 java.lang.Class 上解析成员，
	// 而非类型自身（修复 .class. receiver 精度问题，ClassUtils L218 等）。
	// 纯 Xxx.class（无后续段）保持类型元素（作为 USE/Create 目标是类型引用）。
	if chain.Head.Type == HeadClassLit && len(chain.Segments) > 0 {
		curr = cr.classLiteralContainer()
	}
	cr.seedInstanceCtx(chain.Head, curr)

	// 2. 迭代 Segments。
	lastGood := curr
	for i, seg := range chain.Segments {
		next := cr.resolveSegment(curr, seg, argCount, inferredTypes)
		if next == nil {
			// 断链：回退 lastGood。
			return lastGood
		}
		lastGood = next
		curr = next
		// 方法/字段段解析成功后，后续段仍是实例上下文（链式接收者）。
		cr.instanceCtx = seg.Kind != SegmentClass
		// new/cast 的头部类型文本只对首段有效；续段由 specializedType 承接。
		if i == 0 {
			cr.headTypeText = ""
		}
	}

	return lastGood
}

// foldQualifiedTypeHead 把「以包名开头、后续段拼成类型名」的前导 field 段
// 合并为类型头，避免全限定静态调用/字段访问在包段上逐段解析而错拼目标 QN。
// 仅当头部不是变量/字段（包名不会解析为变量）且至少折入一个段时生效。
func (cr *ChainResolver) foldQualifiedTypeHead(chain *ExpressionChain) {
	if chain.Head.Type != HeadIdent || len(chain.Segments) == 0 {
		return
	}
	// 头部能解析为变量/字段时是普通接收者链（obj.inner.field），不得折叠；
	// 解析为类型时仍可折叠（`Outer.Inner.staticMethod()` 的类型前缀）。
	if ele := cr.resolveVarInScope(chain.Head.ASTNode, chain.Head.Name); ele != nil &&
		(ele.Kind == model.Variable || ele.Kind == model.Field || ele.Kind == model.EnumConstant) {
		return
	}
	name := chain.Head.Name
	consumed := -1
	for i, seg := range chain.Segments {
		if seg.Kind != SegmentField {
			break
		}
		name = cr.gc.BuildQualifiedName(name, seg.Name)
		if !cr.isTypePrefix(name) {
			continue
		}
		consumed = i
	}
	if consumed < 1 {
		return
	}
	chain.Head = ExpressionHead{
		Type:    HeadType,
		Name:    name,
		ASTNode: chain.Head.ASTNode,
		RawText: name,
	}
	chain.Segments = chain.Segments[consumed+1:]
}

// isTypePrefix 判断点分文本是否为可解析的类型前缀：优先精确命中源码类型；
// 否则按「末段首字母大写」识别外部全限定类型（`java.nio.ByteBuffer`）。
func (cr *ChainResolver) isTypePrefix(name string) bool {
	if def, ok := core.FindByQualifiedNameScoped(cr.gc, cr.fc, name); ok && isTypeKind(def.Element.Kind) {
		return true
	}
	for _, e := range helper.PreciseResolveType(cr.gc, cr.fc, name) {
		if e != nil && isTypeKind(e.Element.Kind) {
			return true
		}
	}
	last := name[strings.LastIndex(name, ".")+1:]
	if last == "" {
		return false
	}
	r := []rune(last)[0]
	return r >= 'A' && r <= 'Z'
}

// seedInstanceCtx 依据头部类型与解析结果初始化 instanceCtx。
func (cr *ChainResolver) seedInstanceCtx(head ExpressionHead, resolved *model.CodeElement) {
	switch head.Type {
	case HeadNewExpr, HeadThis, HeadSuper, HeadImplicitMethod, HeadCastExpr, HeadCtorInvoke:
		// new X(...)、this、super、隐式 this.method()、cast 后调用、构造器调用 -> 实例上下文。
		cr.instanceCtx = true
	case HeadIdent:
		// 标识符解析为变量/字段 -> 实例接收者；解析为类型 -> 静态访问。
		cr.instanceCtx = resolved != nil && (resolved.Kind == model.Variable || resolved.Kind == model.Field)
	case HeadType:
		// 显式类型名 -> 静态访问。
		cr.instanceCtx = false
	case HeadClassLit:
		// 类字面量 Xxx.class：无段时为类型引用（静态）；带段时接收者为 java.lang.Class
		// 实例（getCanonicalName() 等实例方法），由 ResolveChain 在覆盖 curr 后置位。
		cr.instanceCtx = true
	}
}

// resolveHead 解析头部符号，返回当前类型对应的 CodeElement。
// argCount/inferredTypes 供隐式方法调用头的重载消解使用；hasSegments 标记链上是否存在后续段
// （用于区分独立构造调用与匿名类实例化的链式调用）。
func (cr *ChainResolver) resolveHead(head ExpressionHead, relType model.DependencyType, argCount int, inferredTypes []string, hasSegments bool) *model.CodeElement {
	switch head.Type {
	case HeadThis:
		cls := cr.currentClass(head.ASTNode)
		if cls == nil {
			return nil
		}
		// C-7 限定 this：X.this 的 Name 携带限定类型名 X（非裸 "this"）。
		// 优先解析到限定类型 X，使后续方法/字段段在 X 的实例成员上解析；
		// X 未解析（外部/未注册）时回退当前类，保证链不断裂。
		if head.Name != "" && head.Name != "this" {
			if typeEle := cr.resolveTypeFromNameAt(head.ASTNode, head.Name); typeEle != nil && isTypeKind(typeEle.Kind) {
				return typeEle
			}
			return cls
		}
		return cls

	case HeadSuper:
		cls := cr.currentClass(head.ASTNode)
		if cls == nil {
			return nil
		}
		// super -> 父类。
		if sc, ok := cls.Extra.Mores[constants.ClassSuperClass].(string); ok && sc != "" {
			if parents := helper.ResolveInheritanceParent(cr.gc, cr.fc, cls, helper.Clean(sc)); len(parents) > 0 {
				return parents[0].Element
			}
		}
		return nil

	case HeadNewExpr:
		// 记录构造类型文本（含泛型实参），供首段在类型接收者上建立类型实参环境。
		cr.headTypeText = head.Name
		// 匿名类实例化的链式调用：new Runnable(){...}.run() 应解析到匿名类自身，
		// 而非接口类型（否则后续 .run() 段会在 Runnable 接口上查找，丢失匿名类方法）。
		// 仅当链上存在后续段（链式调用）且为 Call 关系时启用；
		// 独立 new X(){...}（无后续段）是构造调用，仍解析到构造类型本身（如 Runnable）。
		if relType == model.Call && hasSegments && head.ASTNode != nil && hasClassBodyNode(head.ASTNode) {
			if anon := cr.currentAnonClass(head.ASTNode); anon != nil {
				return anon
			}
		}
		typeElem := cr.resolveTypeStrictAt(head.ASTNode, head.Name)
		// 独立构造调用（无后续段）：解析到真实构造器元素，QN = 类QN.类名(参数类型列表)。
		// 否则会退化为类 QN（再被 enricher 补成 "类QN()"），与 collector 产出的构造器
		// 元素 QN 对不上，导致关系目标悬空。
		if relType == model.Call && !hasSegments && typeElem != nil &&
			!typeElem.IsFormExternal && isTypeKind(typeElem.Kind) {
			return cr.resolveConstructor(typeElem, argCount, inferredTypes)
		}
		return typeElem

	case HeadCastExpr:
		// 记录强转目标类型文本（含泛型实参），供首段建立类型实参环境。
		cr.headTypeText = head.CastType
		return cr.resolveTypeStrictAt(head.ASTNode, head.CastType)

	case HeadImplicitMethod:
		// 无接收者的隐式方法调用（this.method()）。
		cls := cr.currentClass(head.ASTNode)
		if cls != nil {
			mr := NewMemberResolver(cr.gc, cr.fc)
			if resolved := mr.ResolveMethod(cls, head.Name, argCount, inferredTypes, false); resolved != nil {
				cr.specializeResolvedMember(cls, head.ASTNode, resolved)
				return resolved
			}
			// 匿名类/局部类内未命中：沿词法外层类回溯解析。
			// 例：匿名类 run() 内调用外部类方法 simpleMethod()，currentClass 返回匿名类，
			// 本类/父类均无该方法，需回溯到外部类 CallRelationSuite 查找。
			for outer := cr.outerClassOf(cls); outer != nil; outer = cr.outerClassOf(outer) {
				if resolved := mr.ResolveMethod(outer, head.Name, argCount, inferredTypes, false); resolved != nil {
					cr.specializeResolvedMember(outer, head.ASTNode, resolved)
					return resolved
				}
			}
		}
		// 静态导入的方法：`import static a.b.C.foo;` 后的裸名调用 foo(...)。
		// 本类/父类均无该方法时，按静态导入路径用「去参 QN」重载索引解析
		// （import 路径不含参数列表，方法 QN 含 `(参数)`，精确查找会 miss）。
		return cr.resolveStaticImportedMethod(head.Name)

	case HeadIdent:
		// 可能是变量、字段、类名。
		return cr.resolveIdent(head)

	case HeadType:
		return cr.resolveTypeStrictAt(head.ASTNode, head.Name)

	case HeadClassLit:
		// Xxx.class 头部：解析为类型元素本身。带后续段时由 ResolveChain 覆盖为
		// java.lang.Class 容器（成员解析），纯 class 引用保持类型元素。
		return cr.resolveTypeStrictAt(head.ASTNode, head.Name)

	case HeadCtorInvoke:
		return cr.resolveCtorInvoke(head, argCount, inferredTypes)
	}
	return nil
}

// isPackageLevelTypeShadowedByImport 判断作用域回溯得到的元素是否为「同包顶层类型」，
// 且该短名存在指向其它 QN 的单类型导入。此时应按 JLS §7.5.1 让 import 优先，
// 由类型解析入口重新解析，而不是直接当作接收者类型。
func (cr *ChainResolver) isPackageLevelTypeShadowedByImport(ele *model.CodeElement, symbol string) bool {
	if !isTypeKind(ele.Kind) {
		return false
	}
	// 只有包级顶层类型（QN == 包名.短名）才受 import 遮蔽；成员/嵌套类型由作用域优先。
	pkgQN := cr.gc.BuildQualifiedName(helper.PackageNameOf(cr.fc), symbol)
	if pkgQN == "" || ele.QualifiedName != pkgQN {
		return false
	}
	for _, imp := range cr.fc.Imports()[symbol] {
		if imp.BoolAttr(constants.ImportAttrIsWildcard) || imp.Kind == model.Constant {
			continue
		}
		if imp.RawImportPath != ele.QualifiedName {
			return true
		}
	}
	return false
}

// resolveSegment 解析链中的一段。
func (cr *ChainResolver) resolveSegment(curr *model.CodeElement, seg ExpressionSegment, argCount int, inferredTypes []string) *model.CodeElement {
	if curr == nil {
		return nil
	}

	mr := NewMemberResolver(cr.gc, cr.fc)

	// 链式方法接收者：方法段的后续段应在方法返回类型上解析成员。
	// 例：new Builder().name().age() 中，name() 段解析后返回 Method(name)，
	// 下一段 age 应在其返回类型 Builder 上查找，而非 Method 元素自身。
	if curr.Kind == model.Method {
		if container := cr.methodReturnContainer(curr, seg.ASTNode); container != nil {
			switch seg.Kind {
			case SegmentMethod:
				if resolved := mr.ResolveMethod(container, seg.Name, argCount, inferredTypes, false); resolved != nil {
					// 接收者类型实参来自上一段方法的具体化返回类型（curr），而非容器元素自身。
					cr.specializeResolvedMember(curr, seg.ASTNode, resolved)
					cr.propagateGenericElement(resolved)
					return resolved
				}
				// 外部返回类型接收者兜底（C-3 #95）：仅当 curr 为外部方法（如 varGenericElem 传播
				// 返回类型的 Supplier.get）时，用接收者容器 QN 构造外部方法符号，避免落入底部
				// switch 用方法自身 QN 拼出被污染的裸名（Supplier.get.forExecutables()）。
				// 内部方法返回外部类型（如 getList().add）保持旧断链语义（方法 QN 链），不在此兜底。
				if curr.IsFormExternal {
					return model.NewExternalElement(model.Method, seg.Name, cr.gc.BuildQualifiedName(container.QualifiedName, seg.Name))
				}
			case SegmentField:
				if resolved := mr.ResolveField(container, seg.Name, false); resolved != nil {
					cr.specializeResolvedMember(curr, seg.ASTNode, resolved)
					return resolved
				}
			}
		}
	}

	// 实例变量/字段接收者：先按声明类型解析成员，再回退到变量自身 QN。
	// 例：user.getName() 中 curr=Variable(user)，声明类型 User -> 在 User 上查 getName。
	if curr.Kind == model.Variable || curr.Kind == model.Field {
		// 声明类型不可知（lambda 推断形参 inferred / var）的普通方法调用：无法确定成员类型，
		// 既解析不到源码方法、也不应据未知类型构造外部伪符号（否则产出
		// `inferred.getRestructureMapper()` / `var.foo()` 之类的悬空 CALL）。与 docs 中
		// 「var 接收者 CALL 不产出、USE 照常」的口径一致。
		// 方法引用例外：仍走底部分支的「词法外层 + 短名」兜底（input::getGroup）。
		if seg.Kind == SegmentMethod && !seg.IsMethodRef && cr.receiverTypeUnknown(curr) {
			return nil
		}
		// 方法引用且声明类型不可知（lambda 形参 inferred / var）：无法确定成员，
		// 交由底部 SegmentMethod 分支走「词法外层 + 短名」兜底，
		// 避免在此按外部类型构造 `inferred.getGroup()` 伪符号。
		if !(seg.IsMethodRef && cr.receiverTypeUnknown(curr)) {
			if container := cr.receiverContainer(curr, seg.ASTNode); container != nil {
				switch seg.Kind {
				case SegmentMethod:
					if resolved := mr.ResolveMethod(container, seg.Name, argCount, inferredTypes, false); resolved != nil {
						cr.specializeResolvedMember(curr, seg.ASTNode, resolved)
						cr.propagateGenericElement(resolved)
						return resolved
					}
					// C-3 #95：接收者字段/变量类型为单类型参数容器 C<X>（如 Supplier<X>）上的
					// get 型方法（如 .get()）语义上返回类型参数 X。将 X 作为外部方法返回类型写入，
					// 使后续段（.getArgumentsForConstraint()）的 methodReturnContainer 能在 X 上继续
					// 解析，而非断链为 Supplier.get.getArgumentsForConstraint() 外部裸名。
					// 仅依赖源码内类型文本的泛型实参，不建外部类型签名映射表。
					// 收窄条件（spring 全量 100 文件验证）：仅「get 开头方法 + 单类型参数容器」
					// 才传播——List<X>.stream()/Map<K,V>.values()/Set<X>.iterator() 等包装型
					// 方法返回非 X，若误传播会把后续段错误解析到 X 上（泛型实参污染）。
					if elemType := cr.varGenericElem(curr); elemType != "" &&
						strings.HasPrefix(seg.Name, "get") && cr.singleTypeArg(curr) {
						ext := model.NewExternalElement(model.Method, seg.Name, cr.gc.BuildQualifiedName(container.QualifiedName, seg.Name))
						ext.GetMores()[constants.MethodReturnType] = elemType
						return ext
					}
					// 外部类型接收者：ResolveMethod 无成员定义，改用接收者类型 QN 构造外部方法符号。
					// 例：exchange.getRequest() -> org.springframework.web.server.ServerWebExchange.getRequest()，
					// 而非 ...lambda$1.exchange.getRequest()（变量 QN 污染）。
					return model.NewExternalElement(model.Method, seg.Name, cr.gc.BuildQualifiedName(container.QualifiedName, seg.Name))
				case SegmentField:
					if resolved := mr.ResolveField(container, seg.Name, false); resolved != nil {
						cr.specializeResolvedMember(curr, seg.ASTNode, resolved)
						return resolved
					}
				}
			}
		}
	}

	switch seg.Kind {
	case SegmentField:
		// 静态字段访问（curr 是类型且非实例上下文）或实例字段访问。
		isStatic := !cr.instanceCtx && (curr.Kind == model.Class || curr.Kind == model.Interface || curr.Kind == model.Enum)
		if resolved := mr.ResolveField(curr, seg.Name, isStatic); resolved != nil {
			cr.specializeResolvedMember(curr, seg.ASTNode, resolved)
			return resolved
		}
		// 类型接收者上的字段解析失败（C-8）：
		// 外部类型（HttpStatus.NOT_FOUND）、外部继承实例字段（this.pageContext，父类不在符号表）、
		// 缺失的接口常量（AnnotationFilter.PLAIN）——统一构造外部字段符号并继续链，
		// 而非断链回退类型头（否则回退的类型头会被 alignElementWithRelType 虚增为构造器 CALL）。
		if curr != nil && isTypeKind(curr.Kind) {
			return model.NewExternalElement(model.Field, seg.Name, cr.gc.BuildQualifiedName(curr.QualifiedName, seg.Name))
		}
		return nil

	case SegmentMethod:
		// 方法调用：curr 为类型且处于静态上下文（类型名/静态链）时按静态解析，
		// 否则（new 表达式/变量/cast 后调用等实例接收者）按实例解析。
		// 方法引用 `Type::method` 是非绑定引用：接收者类型上的静态/实例方法都合法
		//（如 `MergedAnnotation::isPresent` 引用接口的实例方法），不走静态过滤。
		isStatic := !seg.IsMethodRef && !cr.instanceCtx &&
			(curr.Kind == model.Class || curr.Kind == model.Interface || curr.Kind == model.Enum)
		resolved := mr.ResolveMethod(curr, seg.Name, argCount, inferredTypes, isStatic)
		if resolved == nil && seg.IsMethodRef && !curr.IsFormExternal {
			// 方法引用目标不在接收者类型上时，回退到词法外层类（含当前类）查找同名方法。
			// 例：`AnnoFilter::matches` 的 matches 定义在外层类 C8FullProbe 上。
			// 仅限源码类型接收者：外部类型（如 Guava CacheBuilder）成员不在符号表内，
			// 回退外层类会把 `CacheBuilder.newBuilder()::build` 错配到本类的同名方法。
			resolved = cr.resolveMethodRefInEnclosing(seg, argCount, inferredTypes,
				(curr.Kind == model.Variable || curr.Kind == model.Field) && cr.receiverTypeUnknown(curr))
		}
		if resolved == nil {
			// 方法引用的接收者类型不可知（lambda 推断形参 / var）：既无法确定成员，
			// 也不得按变量自身 QN 拼出 `...lambda$N.x.getName()` 之类的伪方法引用。
			// 返回 nil 使链回退到接收者变量，由动作层按「未知类型不产 CALL」丢弃。
			if seg.IsMethodRef && (curr.Kind == model.Variable || curr.Kind == model.Field) &&
				cr.receiverTypeUnknown(curr) {
				return nil
			}
			// 兜底：构造外部方法符号。
			return model.NewExternalElement(model.Method, seg.Name, cr.gc.BuildQualifiedName(curr.QualifiedName, seg.Name))
		}

		cr.specializeResolvedMember(curr, seg.ASTNode, resolved)
		// 泛型元素类型传播：解析返回值类型并缓存。
		cr.propagateGenericElement(resolved)
		return resolved

	case SegmentArray:
		// 数组下标读取：消费泛型元素类型。
		if elemType, ok := cr.genericElem[curr.QualifiedName]; ok {
			return cr.resolveTypeFromNameAt(seg.ASTNode, elemType)
		}
		// 方法返回数组（T[] / Dest[]）：元素类型即返回类型去掉一维数组。
		// methodReturnContainer 的 Clean 会剥离 []，得到元素类型容器。
		// 仅限返回类型确为数组；非数组返回值的下标访问保持原有断链语义。
		if curr.Kind == model.Method {
			// 外部方法（NewExternalElement）没有 Extra，不能用 curr.Extra 直接取 Mores。
			rt := cr.specializedType[curr]
			if rt == "" {
				rt = memberTypeText(curr)
			}
			if strings.HasSuffix(strings.TrimSpace(rt), "[]") {
				if elem := cr.methodReturnContainer(curr, seg.ASTNode); elem != nil {
					return elem
				}
			}
		}
		return curr

	case SegmentClass:
		// 嵌套类访问。
		return cr.resolveTypeFromName(cr.gc.BuildQualifiedName(curr.QualifiedName, seg.Name))
	}
	return nil
}

// resolveMethodRefInEnclosing 在方法引用所在类的词法外层链上查找同名方法。
// 用于 `AnnoFilter::matches` 这类接收者类型上不存在、但定义在外层类上的方法引用
// （matches 定义于 C8FullProbe，引用点也在 C8FullProbe 内）。
func (cr *ChainResolver) resolveMethodRefInEnclosing(seg ExpressionSegment, argCount int, inferredTypes []string, allowShortName bool) *model.CodeElement {
	cls := cr.currentClass(seg.ASTNode)
	if cls == nil {
		return nil
	}
	mr := NewMemberResolver(cr.gc, cr.fc)
	for outer := cls; outer != nil; outer = cr.outerClassOf(outer) {
		if resolved := mr.ResolveMethod(outer, seg.Name, argCount, inferredTypes, false); resolved != nil {
			return resolved
		}
	}
	// 接收者类型不可知（如 lambda 形参 `input::getGroup`，声明类型为 inferred）时，
	// 按方法名做短名检索兜底，只接受源码 Method。旧实现（不拆方法引用）正是靠
	// resolveIdent 的类型名兜底命中同名方法，此处保持等价语义。
	// 仅限类型未知的接收者：已知类型（含外部类型）上查不到成员即应断链，
	// 否则 `annotations::add` 会错配到无关的源码 add 方法。
	if allowShortName {
		for _, def := range helper.PreciseResolve(cr.gc, cr.fc, seg.Name) {
			if def.Element.Kind == model.Method && !def.Element.IsFormExternal {
				return def.Element
			}
		}
	}
	return nil
}

// receiverTypeUnknown 判断变量/字段的声明类型是否不可知（lambda 形参 inferred / var / 空）。
func (cr *ChainResolver) receiverTypeUnknown(elem *model.CodeElement) bool {
	return helper.IsUnknownDeclaredType(elem)
}

// resolveConstructor 在目标类型及其父类链上查找构造器元素（含重载消解）。
// 未命中时：
//   - Interface / Annotation 不可能有构造器（如匿名类实例化 `new Iface(){}`），返回 nil，
//     交由调用方兜底为外部符号（Balanced 下被降噪），避免产出悬空的 `Iface.Iface()`；
//   - Class / Enum 返回类型元素本身，交由 alignElementWithRelType 补构造器名段
//     （源码类但构造器未被收集时的旧语义兜底）。
func (cr *ChainResolver) resolveConstructor(typeElem *model.CodeElement, argCount int, inferredTypes []string) *model.CodeElement {
	if typeElem == nil {
		return nil
	}
	mr := NewMemberResolver(cr.gc, cr.fc)
	if elem := cr.resolveCtorOnType(mr, typeElem, typeElem.Name, argCount, inferredTypes); elem != nil {
		return elem
	}
	if typeElem.Kind == model.Interface || typeElem.Kind == model.KAnnotation {
		return nil
	}
	return typeElem
}

// resolveCtorInvoke 解析显式构造器调用（super() / this() / TypeName(...)）。
// 定位目标类型后，沿继承链查找同名构造器（含重载消解）。
func (cr *ChainResolver) resolveCtorInvoke(head ExpressionHead, argCount int, inferredTypes []string) *model.CodeElement {
	ref := head.CtorRef
	if ref == "" {
		return nil
	}

	// 1. 定位目标类型元素。
	var targetType *model.CodeElement
	switch ref {
	case "super":
		// super() -> 当前类 -> 父类。
		cls := cr.currentClass(head.ASTNode)
		if cls == nil {
			return nil
		}
		if sc, ok := cls.Extra.Mores[constants.ClassSuperClass].(string); ok && sc != "" {
			if parents := helper.ResolveInheritanceParent(cr.gc, cr.fc, cls, helper.Clean(sc)); len(parents) > 0 {
				targetType = parents[0].Element
			}
		}
		if targetType == nil {
			return nil
		}
	case "this":
		// this() -> 当前类。
		targetType = cr.currentClass(head.ASTNode)
		if targetType == nil {
			return nil
		}
	default:
		// TypeName(...) -> 按类型名解析（可能是同文件/同包/import 类型）。
		targetType = cr.resolveTypeStrictAt(head.ASTNode, ref)
		if targetType == nil || !isTypeKind(targetType.Kind) {
			return nil
		}
	}

	// 2. 沿类型及其父类链查找构造器。
	mr := NewMemberResolver(cr.gc, cr.fc)
	ctorName := targetType.Name
	if elem := cr.resolveCtorOnType(mr, targetType, ctorName, argCount, inferredTypes); elem != nil {
		return elem
	}

	// 3. 兜底：构造外部构造器符号（QN=类型QN.构造器名）。
	return model.NewExternalElement(model.Method, ctorName, cr.gc.BuildQualifiedName(targetType.QualifiedName, ctorName))
}

// resolveCtorOnType 在目标类型及其父类链上查找构造器。
func (cr *ChainResolver) resolveCtorOnType(mr *MemberResolver, elem *model.CodeElement, ctorName string, argCount int, inferredTypes []string) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}

	// 当前类型查找构造器。
	if resolved := mr.ResolveMethod(elem, ctorName, argCount, inferredTypes, false); resolved != nil {
		return resolved
	}

	// 沿父类递归（构造器不继承，但 super() 需在父类链上找，此路径兜底覆盖显式父类构造器）。
	if sc, ok := elem.Extra.Mores[constants.ClassSuperClass].(string); ok && sc != "" {
		if parents := helper.ResolveInheritanceParent(cr.gc, cr.fc, elem, helper.Clean(sc)); len(parents) > 0 {
			if found := cr.resolveCtorOnType(mr, parents[0].Element, ctorName, argCount, inferredTypes); found != nil {
				return found
			}
		}
	}
	return nil
}

// resolveIdent 解析标识符头部：优先变量/字段，其次类名。
// isMethodReferenceName 判断标识符是否为方法引用 `obj::name` 的 name 部分
// （最后一个具名子节点）。`A::new` 的 name 是匿名 token "new"，此时最后一
// 具名子节点是 object（类型名），返回 true 不影响类型解析。
func isMethodReferenceName(node coreast.Node) bool {
	if node == nil {
		return false
	}
	p := node.Parent()
	if p == nil || p.Kind() != "method_reference" || p.NamedChildCount() == 0 {
		return false
	}
	return p.NamedChild(p.NamedChildCount() - 1).Equal(node)
}

func (cr *ChainResolver) resolveIdent(head ExpressionHead) *model.CodeElement {
	symbol := head.Name
	if symbol == "" {
		return nil
	}

	// 1. 尝试作为变量/字段（当前作用域链）。
	if ele := cr.resolveVarInScope(head.ASTNode, symbol); ele != nil {
		// 作用域回溯会在包层级用「包QN.短名」命中同包的顶层<b>类型</b>：例如文件
		// import p1.AResource，而所在包 p2 恰有同名类 p2.AResource 时，
		// resolveVarInScope 返回 p2.AResource（Class），绕过 JLS §7.5.1
		//「单类型导入优先于同包」，使方法引用/类名接收者解析到错误的同包类型。
		// 仅对「包级顶层类型命中」且存在指向别处的单类型导入时交回类型解析入口；
		// 成员类型（如继承/词法外层的 Inner）按 JLS 作用域本就优先于导入，保留命中。
		if cr.isPackageLevelTypeShadowedByImport(ele, symbol) {
			// fall through 到第 2 步类型解析（按导入优先级裁决）
		} else {
			return ele
		}
	}

	// 2. 尝试作为类型名兜底。
	// 注意：PreciseResolve 的 FindByShortName 会把字段/变量短名当类型命中返回。
	// 兜底的本意是解析“类型名”，因此必须对命中的元素做种类甄别，避免把非类型
	// 当作合法结果返回（跨方法/跨类同名变量会串扰——如 else 块变量 userInfo 被
	// 误解析到另一方法的 userInfo，见 Bug B）。
	// 合法放行的非类型命中仅两类：
	//   - Method：方法引用目标（this::foo / Class::foo）无 name 字段，findCoreChain
	//     退化为裸标识符，须借类型兜底命中同名方法；
	//   - Field：静态上下文拦截分支（见下），返回 Class kind 外部元素阻断 USE 产出。
	// 其余非类型命中（Variable 等）一律返回 NIL，交由调用方 generateContextualFallback
	// 产出外部符号（分辨率失败语义）。
	if typeEle := cr.resolveTypeFromNameAt(head.ASTNode, symbol); typeEle != nil {
		if isTypeKind(typeEle.Kind) {
			return typeEle
		}
		// 方法引用目标：this::foo / Class::foo 的 foo 是方法名，类型兜底命中 Method
		// 合法。其它值位置（变量/赋值目标）若同名方法被短名兜底命中，返回 Method
		// 会把 ASSIGN/USE 目标错指成方法（`for (int length = ...)` 命中 Entry.length()）；
		// 此时应视为解析失败，交由外部符号兜底。
		if typeEle.Kind == model.Method && isMethodReferenceName(head.ASTNode) {
			return typeEle
		}
		// 静态导入的字段/常量引用（`import static a.b.Document.URL;` 后的裸名 URL）
		// 在值位置是合法的字段使用。类型兜底经 PreciseResolve 命中该字段（Kind=Field），
		// 但它既不是类型、也不属于当前类（不受静态上下文实例字段拦截），原先会被
		// 归入「其余非类型命中」而拒绝，导致 USE 丢失。仅当存在同名的静态成员导入
		// 且导入路径与该字段 QN 一致时放行，避免把无关同名字段误当合法引用。
		if (typeEle.Kind == model.Field || typeEle.Kind == model.EnumConstant) &&
			cr.isStaticImportTarget(symbol, typeEle) {
			return typeEle
		}
		// 静态上下文拦截仅适用于：裸标识符引用（无显式 receiver 的字段访问）且
		// 目标是当前类自身的实例字段（如静态方法内引用 instanceVar）。
		// 链式调用（new Builder().name()）的 name 段属于 Builder 类，不受此拦截。
		if typeEle.Kind == model.Field && !cr.hasExplicitReceiver(head.ASTNode) &&
			cr.isInStaticContext(head.ASTNode) && cr.isFieldOfCurrentClass(head.ASTNode, typeEle) &&
			typeEle.Extra != nil && !slices.Contains(typeEle.Extra.Modifiers, "static") {
			// 返回 Class kind 的外部元素（而非 nil）：
			// 1) 使 ResolveAction 不落入 generateContextualFallback（其对 Use 兜底为 Field，
			//    会通过 isUseRel 过滤产出非法 USE 关系）；
			// 2) Class kind 会被 isUseRel 过滤（非 Variable/Field），USE 关系不产出，
			//    实现“静态方法内引用实例字段应解析失败”的语义。
			return model.NewExternalElement(model.Class, symbol, cr.contextualQN(symbol))
		}
		// 其余非类型命中（Variable 等）：跨作用域串扰，拒绝。
		return nil
	}

	// 3. 外部兜底。
	return model.NewExternalElement(model.Class, symbol, cr.contextualQN(symbol))
}

// resolveVarInScope 在作用域链中查找变量/字段。
func (cr *ChainResolver) resolveVarInScope(node coreast.Node, symbol string) *model.CodeElement {
	// 委托给 SymbolResolver 的 ResolveVar（通过 gc.Resolver）。
	return cr.gc.Resolver().ResolveVar(cr.gc, cr.fc, node, "", symbol)
}

// isTypeKind 判断 ElementKind 是否为类型类（可作为类型解析结果）。
func isTypeKind(k model.ElementKind) bool {
	switch k {
	case model.Class, model.Interface, model.Enum, model.KAnnotation, model.AnonymousClass:
		return true
	}
	return false
}

// isSourceType 判断是否为源码内的类型元素（排除外部兜底符号），
// 用于类型具体化时区分「真正解析到」与「按简单名构造的外部符号」。
func isSourceType(e *model.CodeElement) bool {
	return e != nil && isTypeKind(e.Kind) && !e.IsFormExternal
}

// receiverContainer 依据变量/字段的声明类型解析接收者容器（类/接口/枚举）。
// 优先用带 QN 的类型（java.variable.type_with_qn / java.field.raw_type 需二次解析），
// 找不到则回退 nil（由调用方继续按变量自身 QN 兜底）。
// node 为使用点（D-1 消歧用）：声明类型为同文件同名嵌套类型时，按引用点外层类作用域选择。
func (cr *ChainResolver) receiverContainer(elem *model.CodeElement, node coreast.Node) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}

	// 优先使用本次链解析中按接收者泛型实参具体化后的声明类型。
	typeQN := cr.specializedType[elem]
	if typeQN == "" {
		typeQN, _ = elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	}
	if typeQN == "" {
		typeQN, _ = elem.Extra.Mores[constants.FieldRawType].(string)
	}
	if typeQN == "" {
		return nil
	}

	container := cr.resolveTypeStrictAt(node, typeQN)
	// 声明类型可能只在「声明该变量/字段的文件」可见（如父类文件内定义的嵌套类型），
	// 使用点所在文件既无 import 也无定义，按使用点解析会退化成外部裸名，
	// 后续成员段全部断裂（`httpClient.events.clear()` 退化为 target=httpClient）。
	// 此时改用元素自身 Path 对应的 FileContext 再解析一次。
	if (container == nil || container.IsFormExternal) && elem.Path != "" {
		if declFC, ok := cr.gc.FileContext(elem.Path); ok && declFC != cr.fc {
			if resolved := helper.PreciseResolve(cr.gc, declFC, typeQN); len(resolved) > 0 {
				if isTypeKind(resolved[0].Element.Kind) {
					container = resolved[0].Element
				}
			}
		}
	}
	if container == nil || !isTypeKind(container.Kind) {
		return nil
	}
	return container
}

// varGenericElem 从变量/字段的声明类型文本中提取泛型实参（C<X> 的 X）。
// 例：Supplier<SpringValidatorAdapter> -> SpringValidatorAdapter；List<Order> -> Order。
// 仅提取单个顶层泛型实参（嵌套泛型取最内层首个实参）；无泛型/类型为空返回空串。
// 用途（C-3 #95）：外部容器（如 java.util.function.Supplier）上的方法段（如 .get()）
// 解析为外部方法且无返回类型元数据时，用泛型实参 X 作为方法返回类型，使后续段
// （.getArgumentsForConstraint()）能在 X 上继续解析。仅依赖源码内类型文本，不建外部
// 类型签名映射表。
func (cr *ChainResolver) varGenericElem(elem *model.CodeElement) string {
	if elem == nil || elem.Extra == nil {
		return ""
	}
	typeText := cr.specializedType[elem]
	if typeText == "" {
		// 泛型实参只存在于原始类型文本：VariableTypeWithQN 已剥离泛型，
		// 优先读 VariableRawType/FieldRawType（与 memberTypeText 顺序一致）。
		typeText, _ = elem.Extra.Mores[constants.VariableRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.FieldRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	}
	if !strings.Contains(typeText, "<") {
		return ""
	}
	start, end := strings.Index(typeText, "<"), strings.LastIndex(typeText, ">")
	if start == -1 || end == -1 || start >= end {
		return ""
	}
	inner := typeText[start+1 : end]
	if strings.Contains(inner, "<") {
		inner = strings.Split(inner, ",")[0]
	}
	// 类型实参可能是数组（`Supplier<Box[]>`）：保留一维/多维后缀，
	// 否则 `.get()[0]` 会按元素类解析（或断链），数组元素的成员调用丢失。
	return helper.CleanPreserveArray(inner)
}

// singleTypeArg 判断变量/字段的声明类型是否为单类型参数容器（C<X>，无逗号分隔的多参数）。
// 例：Supplier<X>/List<X>/AtomicReference<X> -> true；Map<K,V>/ConverterFactory<S,T> -> false。
// 用途（C-3 #95 收窄）：多类型参数容器的 get 方法（如 ConverterFactory<S,T>.getConverter()）
// 返回类型不确定（非首个类型参数），不可用首实参做传播，否则后续段会错误解析到首实参上。
func (cr *ChainResolver) singleTypeArg(elem *model.CodeElement) bool {
	if elem == nil || elem.Extra == nil {
		return false
	}
	typeText := cr.specializedType[elem]
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.VariableRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.FieldRawType].(string)
	}
	if typeText == "" {
		typeText, _ = elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	}
	if !strings.Contains(typeText, "<") {
		return false
	}
	start, end := strings.Index(typeText, "<"), strings.LastIndex(typeText, ">")
	if start == -1 || end == -1 || start >= end {
		return false
	}
	return !strings.Contains(typeText[start+1:end], ",")
}

// specializeResolvedMember 在成功解析成员（方法/字段）后，按接收者当前的具体类型实参
// 环境把成员类型文本中的类型参数替换为具体类型，记录到 specializedType（本次链解析内有效）。
//
// 覆盖：方法返回 T / T[] / Wrapper<T>；字段声明类型 T；接收者来源含变量、字段、
// 方法返回、new/cast、this；类型实参来源含直接声明、父类/接口（多级）实参。
func (cr *ChainResolver) specializeResolvedMember(receiver *model.CodeElement, node coreast.Node, member *model.CodeElement) {
	if member == nil || member.Extra == nil {
		return
	}
	raw := memberTypeText(member)
	if raw == "" {
		return
	}
	// 先清除旧值：同一元素可能被不同类型实参的接收者使用，本次无法具体化时必须回退声明类型。
	delete(cr.specializedType, member)
	env := cr.typeArgEnvForReceiver(receiver, node)
	if len(env) == 0 {
		return
	}
	ownerQN := member.EnclosingQN
	if ownerQN == "" && receiver != nil {
		ownerQN = receiver.QualifiedName
	}
	ownerEnv := env[ownerQN]
	if ownerEnv == nil {
		return
	}
	sp := specializeTypeText(raw, ownerEnv)
	if sp == "" {
		return
	}
	// 仅在「发生了类型参数替换」或「声明类型本身带泛型实参」时记录具体化文本：
	// - 前者是本次修复的目标；
	// - 后者把泛型实参带给后续链段（return_type_with_qn 会剥离泛型实参）。
	// 未替换且无泛型时保持为空，让下游继续使用带 QN 的 return_type_with_qn，
	// 避免用使用点无法解析的简单名替代已有 QN（如未 import 的返回类型）。
	if sp != raw || strings.Contains(raw, "<") {
		if qualified := cr.qualifySpecializedType(raw, sp, member, node); qualified != "" {
			cr.specializedType[member] = qualified
		}
	}
}

// qualifySpecializedType 把具体化后的类型文本转为 QN 文本（外层类型用 QN/已绑定 QN，
// 泛型实参逐项解析为 QN）。无法确定 QN 的实参（类型变量/通配符/未解析）会被丢弃，
// 保留外层类型 QN，避免用使用点不可见的简单名替代 return_type_with_qn。
func (cr *ChainResolver) qualifySpecializedType(raw, sp string, member *model.CodeElement, node coreast.Node) string {
	trim, suffix := splitArraySuffix(sp)
	outer := ""
	if sp != raw {
		if e := cr.resolveTypeStrictAt(node, trim); isSourceType(e) {
			outer = e.QualifiedName
		}
	}
	if outer == "" && member.Kind == model.Method && member.Extra != nil {
		if qn, _ := member.Extra.Mores[constants.MethodReturnTypeWithQN].(string); qn != "" && !strings.Contains(qn, "<") {
			outer = qn
		}
	}
	if outer == "" {
		rawTrim, _ := splitArraySuffix(raw)
		if e := cr.resolveTypeStrictAt(node, rawTrim); isSourceType(e) {
			outer = e.QualifiedName
		}
	}
	if outer == "" {
		return sp
	}
	args := topLevelTypeArgs(trim)
	if len(args) == 0 {
		return outer + suffix
	}
	qargs := make([]string, 0, len(args))
	for _, a := range args {
		// 泛型实参本身可能是数组（`Box<String[]>`）：数组维度属于实参类型身份，
		// 解析基类型后回拼，否则后续 `.get()` 的元素类型会丢掉一维。
		aBase, aSuffix := splitArraySuffix(a)
		ca := helper.Clean(aBase)
		if ca == "" || ca == "?" {
			return outer + suffix
		}
		// 实参允许是外部类型（如 String）；只要求能解析为类型元素。
		// 必须先解析再判类型变量：单大写字母也可能是真实类（如测试 Bean `A`），
		// 只有在符号表中确实解析不到时才当作类型变量丢弃（同 ResolveType 口径）。
		ae := cr.resolveTypeStrictAt(node, ca)
		if ae == nil || !isTypeKind(ae.Kind) {
			// 解析不到（真正的类型变量 T/E 已被 resolveTypeStrictAt 过滤）：
			// 丢弃泛型实参，仅保留外层类型，避免用不可见简单名污染 QN。
			return outer + suffix
		}
		qargs = append(qargs, ae.QualifiedName+aSuffix)
	}
	return outer + "<" + strings.Join(qargs, ",") + ">" + suffix
}

// splitArraySuffix 分离类型文本末尾的数组维度（`T[][]` -> `T`, `[][]`）。
func splitArraySuffix(s string) (string, string) {
	s = strings.TrimSpace(s)
	suffix := ""
	for strings.HasSuffix(s, "[]") {
		suffix += "[]"
		s = strings.TrimSpace(strings.TrimSuffix(s, "[]"))
	}
	return s, suffix
}

// memberTypeText 返回方法/字段/变量的声明类型文本（未具体化）。
func memberTypeText(elem *model.CodeElement) string {
	if elem == nil || elem.Extra == nil {
		return ""
	}
	if elem.Kind == model.Method {
		s, _ := elem.Extra.Mores[constants.MethodReturnType].(string)
		return s
	}
	if s, _ := elem.Extra.Mores[constants.VariableRawType].(string); s != "" {
		return s
	}
	if s, _ := elem.Extra.Mores[constants.FieldRawType].(string); s != "" {
		return s
	}
	s, _ := elem.Extra.Mores[constants.VariableTypeWithQN].(string)
	return s
}

// receiverTypeText 返回当前接收者的类型文本（含泛型实参）。
func (cr *ChainResolver) receiverTypeText(receiver *model.CodeElement, node coreast.Node) string {
	if receiver == nil {
		return ""
	}
	if t := cr.specializedType[receiver]; t != "" {
		return t
	}
	switch receiver.Kind {
	case model.Variable, model.Field:
		raw := memberTypeText(receiver)
		if raw == "" {
			return ""
		}
		// 裸类型参数（如继承自泛型父类的 T value）：在当前位置按声明类的继承层级具体化。
		if receiver.EnclosingQN != "" && cr.resolveTypeStrictAt(node, helper.Clean(raw)) == nil {
			if cls := cr.currentClass(node); cls != nil {
				if env := cr.typeArgEnv(cls.QualifiedName, node); env != nil {
					if m := env[receiver.EnclosingQN]; len(m) > 0 {
						return specializeTypeText(raw, m)
					}
				}
			}
		}
		return raw
	case model.Method:
		// 未记录具体化结果时回退声明返回类型。
		return memberTypeText(receiver)
	default:
		// 类型接收者：new/cast 的原始类型文本，否则用元素自身 QN（沿其继承层级取实参）。
		if cr.headTypeText != "" {
			return cr.headTypeText
		}
		return receiver.QualifiedName
	}
}

// typeArgEnvForReceiver 建立接收者类型及其全部父类/接口的具体类型实参环境。
func (cr *ChainResolver) typeArgEnvForReceiver(receiver *model.CodeElement, node coreast.Node) map[string]map[string]string {
	return cr.typeArgEnv(cr.receiverTypeText(receiver, node), node)
}

// typeArgEnv 从声明类型 text 出发，沿父类/接口继承链构建环境：
// key 为类型 QN，value 为该类型参数名 -> 具体类型文本。
// 父类型文本中的类型参数会用当前类型的环境递归具体化（支持多级继承）。
func (cr *ChainResolver) typeArgEnv(text string, node coreast.Node) map[string]map[string]string {
	env := make(map[string]map[string]string)
	if text == "" {
		return env
	}
	start := cr.resolveTypeStrictAt(node, text)
	if start == nil {
		return env
	}
	type item struct {
		elem    *model.CodeElement
		mapping map[string]string
	}
	queue := []item{{start, bindTypeParams(start, topLevelTypeArgs(text))}}
	visited := make(map[string]bool)
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		qn := it.elem.QualifiedName
		if qn == "" || visited[qn] {
			continue
		}
		visited[qn] = true
		env[qn] = it.mapping
		for _, sup := range supertypeTexts(it.elem) {
			sp := specializeTypeText(sup, it.mapping)
			clean := helper.Clean(sp)
			if clean == "" {
				continue
			}
			parent := cr.resolveTypeStrictAt(node, clean)
			if parent == nil || !isTypeKind(parent.Kind) {
				continue
			}
			queue = append(queue, item{parent, bindTypeParams(parent, topLevelTypeArgs(sp))})
		}
	}
	return env
}

// bindTypeParams 把类型实参按位置绑定到类型声明的类型参数名。
func bindTypeParams(elem *model.CodeElement, args []string) map[string]string {
	m := make(map[string]string)
	names := typeParameterNames(elem)
	for i := 0; i < len(names) && i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		if a == "" || a == "?" {
			continue
		}
		m[names[i]] = a
	}
	return m
}

// supertypeTexts 返回类型的父类/接口声明文本（含泛型实参）。
// 三个继承键统一由 helper.InheritanceSupertypes 读取，避免按 Kind 二选一
// 丢失 enum implements / interface extends。
func supertypeTexts(elem *model.CodeElement) []string {
	return helper.InheritanceSupertypes(elem)
}

// topLevelTypeArgs 返回类型文本的顶层泛型实参（保留原始类型文本，不解析）。
func topLevelTypeArgs(text string) []string {
	start := strings.Index(text, "<")
	if start < 0 {
		return nil
	}
	depth := 0
	end := -1
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end <= start {
		return nil
	}
	return splitTopLevelTypeText(text[start+1 : end])
}

// specializeTypeText 将类型文本中的类型参数名替换为具体类型文本（递归至稳定）。
// 例：env{T:Dest} 下 `Wrapper<T>` -> `Wrapper<Dest>`、`T[]` -> `Dest[]`。
func specializeTypeText(text string, env map[string]string) string {
	if text == "" || len(env) == 0 {
		return text
	}
	cur := text
	for pass := 0; pass < 8; pass++ {
		next := substituteTypeTokens(cur, env)
		if next == cur {
			break
		}
		cur = next
	}
	return cur
}

func substituteTypeTokens(text string, env map[string]string) string {
	var b strings.Builder
	i := 0
	for i < len(text) {
		c := text[i]
		if isTypeIdentStart(c) {
			j := i + 1
			for j < len(text) && isTypeIdentPart(text[j]) {
				j++
			}
			tok := text[i:j]
			if v, ok := env[tok]; ok {
				b.WriteString(v)
			} else {
				b.WriteString(tok)
			}
			i = j
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isTypeIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isTypeIdentPart(c byte) bool {
	return isTypeIdentStart(c) || (c >= '0' && c <= '9')
}

// typeParameterNames 解析类型元素声明的类型参数名（`<S, D>` -> [S, D]）。
func typeParameterNames(container *model.CodeElement) []string {
	if container == nil || container.Extra == nil {
		return nil
	}
	decl, _ := container.Extra.Mores[constants.ClassTypeParameters].(string)
	decl = strings.TrimSpace(decl)
	if !strings.HasPrefix(decl, "<") {
		return nil
	}
	decl = strings.TrimSuffix(strings.TrimPrefix(decl, "<"), ">")
	var names []string
	for _, part := range splitTopLevelTypeText(decl) {
		fields := strings.Fields(part)
		if len(fields) > 0 {
			names = append(names, fields[0])
		}
	}
	return names
}

// splitTopLevelTypeText 按顶层逗号切分泛型文本，忽略嵌套 <> 内的逗号。
func splitTopLevelTypeText(s string) []string {
	var out []string
	depth := 0
	cur := strings.Builder{}
	for _, r := range s {
		switch r {
		case '<':
			depth++
			cur.WriteRune(r)
		case '>':
			depth--
			cur.WriteRune(r)
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
			} else {
				cur.WriteRune(r)
			}
		default:
			cur.WriteRune(r)
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

// classLiteralContainer 返回 java.lang.Class 外部元素，作为 Xxx.class 带段链的接收者容器。
// 成员方法（getCanonicalName/getName/getSimpleName 等）均为 JDK 方法，解析为外部符号。
func (cr *ChainResolver) classLiteralContainer() *model.CodeElement {
	return model.NewExternalElement(model.Class, "Class", "java.lang.Class")
}

// methodReturnContainer 依据方法的返回类型解析接收者容器（类/接口/枚举）。
// 用于链式调用：方法段的后续段在返回类型上解析成员（如 new Builder().name().age()）。
// node 为后续段使用点（D-1 消歧用）：返回类型为同文件同名嵌套类型时按引用点外层类选择。
func (cr *ChainResolver) methodReturnContainer(elem *model.CodeElement, node coreast.Node) *model.CodeElement {
	if elem == nil || elem.Extra == nil {
		return nil
	}

	// 优先使用本次链解析中由接收者泛型实参具体化后的返回类型。
	retQN := cr.specializedType[elem]
	if retQN == "" {
		retQN, _ = elem.Extra.Mores[constants.MethodReturnTypeWithQN].(string)
	}
	if retQN == "" {
		retQN, _ = elem.Extra.Mores[constants.MethodReturnType].(string)
	}
	if retQN == "" || retQN == "void" {
		return nil
	}

	container := cr.resolveTypeStrictAt(node, retQN)
	if container == nil || !isTypeKind(container.Kind) {
		return nil
	}
	return container
}

// resolveTypeStrictAt 在类型位置解析类型名，只接受类型类命中。
// 与 resolveTypeFromNameAt 的区别：同名非类型定义（枚举常量/字段/变量遮蔽类型名，
// 如 `enum CacheType { ConcurrentHashMap }` 内的 `new ConcurrentHashMap<>()`）不得作为
// 类型结果返回，须按 import / 同包 / 全局 QN 重新解析，仍未命中则产外部类型符号。
func (cr *ChainResolver) resolveTypeStrictAt(node coreast.Node, name string) *model.CodeElement {
	// 已是完整 QN 的声明类型（如局部类参数 `...Test.method().Target`）直接命中：
	// helper.Clean 会把 QN 在首个 "(" 处截断（方法 QN 自带参数列表），
	// 先按原样精确查找可避免嵌套类的声明类型解析失败。
	if name != "" {
		if def, ok := core.FindByQualifiedNameScoped(cr.gc, cr.fc, name); ok && isTypeKind(def.Element.Kind) {
			return def.Element
		}
	}
	clean := helper.Clean(name)
	if clean == "" {
		return nil
	}

	// 统一作用域解析：文件内短名（按 node 消歧）→ 词法外层/继承成员类型 →
	// 单类型导入 → 同包/通配/静态导入 → 全局 QN。表达式层（字段/方法返回接收者、
	// cast/new/throws、点分嵌套）都走这一入口，避免各入口各缺一种作用域。
	if elem := helper.ResolveTypeNameAt(cr.gc, cr.fc, node, clean); elem != nil {
		return elem
	}
	// 单大写字母且未命中：视为泛型类型变量，不产外部类型依赖。
	if helper.IsTypeVariable(clean) {
		return nil
	}

	// 外部类型兜底：有 import 用 import 包前缀，否则归 <external>（与 ResolveType 口径一致）。
	qn, pkg := clean, "<external>"
	if imps, ok := cr.fc.Imports()[clean]; ok {
		for _, imp := range imps {
			if imp.BoolAttr(constants.ImportAttrIsWildcard) {
				continue
			}
			qn, pkg = imp.RawImportPath, helper.PkgOf(imp.RawImportPath)
			break
		}
	}
	return &model.CodeElement{Name: clean, QualifiedName: qn, NamespaceQN: pkg, Kind: model.Class, IsFormExternal: true}
}

// resolveTypeFromName 将类型名解析为类型元素。
func (cr *ChainResolver) resolveTypeFromName(name string) *model.CodeElement {
	name = helper.Clean(name)
	if name == "" {
		return nil
	}
	return cr.gc.Resolver().ResolveType(cr.gc, cr.fc, name, model.Class)
}

// resolveTypeFromNameAt 将类型名解析为类型元素，node 为引用点（D-1 消歧用）。
// 同一文件存在多个同名嵌套类型时（如 DataBufferUtils 的 Read/WriteCompletionHandler.Attachment），
// 依据引用点所在的外层类作用域优先选择，避免按文件收集顺序错配到先定义者。
func (cr *ChainResolver) resolveTypeFromNameAt(node coreast.Node, name string) *model.CodeElement {
	name = helper.Clean(name)
	if name == "" {
		return nil
	}
	if node != nil && !strings.Contains(name, ".") {
		if defs, ok := cr.fc.FindByShortName(name); ok {
			if scoped := helper.ResolveInScope(cr.gc, cr.fc, node, defs); len(scoped) > 0 {
				// 只接受类型类命中：同文件的枚举常量/字段/变量可能与被引用类型同名
				// （如 enum CacheType { ConcurrentHashMap } 内 `new ConcurrentHashMap<>()`），
				// 直接返回非类型会把类型引用错解析成同名成员。
				if isTypeKind(scoped[0].Element.Kind) {
					return scoped[0].Element
				}
			}
		}
	}
	return cr.gc.Resolver().ResolveType(cr.gc, cr.fc, name, model.Class)
}

// hasExplicitReceiver 判断该标识符是否作为字段/方法访问的接收者目标（x.name / x.name()）。
// 若 identifier 是 field_access / method_invocation 的 name 字段，则属于链式访问，
// 不做静态上下文拦截（receiver 是新对象/变量，非静态 this）。
func (cr *ChainResolver) hasExplicitReceiver(node coreast.Node) bool {
	if node == nil {
		return false
	}
	p := node.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "field_access", "method_invocation", "method_reference":
		nameNode := p.ChildByFieldName("name")
		if nameNode != nil && nameNode.Equal(node) {
			return true
		}
	}
	return false
}

// resolveStaticImportedMethod 解析裸名调用的静态导入方法，同时覆盖
// 显式导入（`import static a.b.C.foo;`）与通配导入（`import static a.b.C.*;`）。
// import 路径不含参数列表，而方法 QN 含 `(参数)`，精确查找会 miss，故用「去参 QN」
// 的重载候选索引命中；仅在存在对应静态导入时生效，避免把无导入的裸名误解析到
// 同包/全局的同名方法。
func (cr *ChainResolver) resolveStaticImportedMethod(symbol string) *model.CodeElement {
	for _, qn := range helper.StaticImportMemberQNs(cr.fc, symbol) {
		if cands, ok := cr.gc.FindOverloadCandidates(qn); ok && len(cands) > 0 {
			return cands[0].Element
		}
	}
	return nil
}

// isStaticImportTarget 判断 symbol 是否通过 `import static` 导入了 elem
// （显式导入或通配导入）。
// 值位置上的裸名字段/常量引用（如 `import static a.b.Document.URL;` 后的 URL，
// 或 `import static a.b.Document.*;` 后的 URL）依赖此判定：类型兜底经
// PreciseResolve 命中该字段后，需确认它确实由静态导入引入，才允许作为合法
// 字段使用返回，避免误放行无关的同名跨类字段。
func (cr *ChainResolver) isStaticImportTarget(symbol string, elem *model.CodeElement) bool {
	if elem == nil || elem.QualifiedName == "" {
		return false
	}
	for _, qn := range helper.StaticImportMemberQNs(cr.fc, symbol) {
		if qn == elem.QualifiedName {
			return true
		}
	}
	return false
}

// isFieldOfCurrentClass 判断字段是否属于当前代码所在类。
func (cr *ChainResolver) isFieldOfCurrentClass(node coreast.Node, field *model.CodeElement) bool {
	cls := cr.currentClass(node)
	if cls == nil || field == nil {
		return false
	}
	owner := helper.GetOwnerClassQNScoped(cr.gc, cr.fc, field)
	return owner != "" && owner == cls.QualifiedName
}

// isInStaticContext 判断当前代码是否位于静态上下文（静态方法/静态块/静态字段初始化）。
func (cr *ChainResolver) isInStaticContext(node coreast.Node) bool {
	container := helper.GetBestElement(cr.fc, node, []model.ElementKind{model.Method, model.ScopeBlock, model.Field})
	if container != nil && container.Extra != nil {
		return slices.Contains(container.Extra.Modifiers, "static")
	}
	// 兜底：无静态容器则视为非静态上下文（保守返回 false）。
	return false
}

// currentClass 定位当前代码所在的类。
func (cr *ChainResolver) currentClass(node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	return helper.GetBestElement(cr.fc, node, []model.ElementKind{model.Class, model.Interface, model.AnonymousClass, model.Enum})
}

// currentAnonClass 定位 new 表达式对应的匿名类元素。
func (cr *ChainResolver) currentAnonClass(node coreast.Node) *model.CodeElement {
	if node == nil {
		return nil
	}
	return helper.GetBestElement(cr.fc, node, []model.ElementKind{model.AnonymousClass})
}

// hasClassBodyNode 判断 object_creation_expression 是否携带 class_body（匿名类）。
func hasClassBodyNode(node coreast.Node) bool {
	if node == nil || node.Kind() != "object_creation_expression" {
		return false
	}
	for i := 0; i < node.NamedChildCount(); i++ {
		if node.NamedChild(i).Kind() == "class_body" {
			return true
		}
	}
	return false
}

// outerClassOf 依据元素在符号库中的父级关系回溯词法外层类。
// 匿名类/局部类的 ParentQN 指向其声明所在的外层方法/类，逐级上溯直到类元素。
func (cr *ChainResolver) outerClassOf(elem *model.CodeElement) *model.CodeElement {
	if elem == nil || elem.QualifiedName == "" {
		return nil
	}
	entry, ok := core.FindByQualifiedNameScoped(cr.gc, cr.fc, elem.QualifiedName)
	if !ok {
		return nil
	}
	prevQN := entry.ParentQN
	for prevQN != "" {
		if parent, ok := core.FindByQualifiedNameScoped(cr.gc, cr.fc, prevQN); ok {
			if isTypeKind(parent.Element.Kind) {
				return parent.Element
			}
			prevQN = parent.ParentQN
			continue
		}
		break
	}
	return nil
}

// propagateGenericElement 从方法返回类型提取泛型元素类型并缓存到 genericElem。
// 形如 List<Order> getOrders() -> genericElem[methodQN] = Order。
func (cr *ChainResolver) propagateGenericElement(method *model.CodeElement) {
	if method.Extra == nil {
		return
	}
	rt := cr.specializedType[method]
	if rt == "" {
		rt, _ = method.Extra.Mores[constants.MethodReturnType].(string)
	}
	if !strings.Contains(rt, "<") {
		return
	}
	start, end := strings.Index(rt, "<"), strings.LastIndex(rt, ">")
	if start == -1 || end == -1 || start >= end {
		return
	}
	inner := rt[start+1 : end]
	if strings.Contains(inner, "<") {
		// 嵌套泛型取最内层？这里取首个顶层实参即可。
		inner = strings.Split(inner, ",")[0]
	}
	inner = helper.CleanPreserveArray(inner)
	if inner == "" {
		return
	}
	// 仅当该元素类型在符号库中命中才传播（避免传播未知类型）。
	// 用 PreciseResolve 支持短名（同文件/同包/嵌套类）解析，而非仅限精确 QN。
	// 数组实参（`Box[]`）按组件类型判断是否可解析，但传播保留完整数组后缀。
	innerBase, _ := helper.SplitArraySuffix(inner)
	if len(helper.PreciseResolve(cr.gc, cr.fc, innerBase)) > 0 || helper.IsBoxedPrimitive(innerBase) {
		cr.genericElem[method.QualifiedName] = inner
	}
}

// contextualQN 依据 import 表拼装外部符号 QN。
func (cr *ChainResolver) contextualQN(symbol string) string {
	if imps, ok := cr.fc.Imports()[symbol]; ok && len(imps) > 0 {
		return imps[0].RawImportPath
	}
	return symbol
}
