# Changelog

本文件记录项目的所有重要变更。

格式基于 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本遵循 [Semantic Versioning](https://semver.org/)。

## [Unreleased]

## [0.1.0] - 2026-12-16

首个公开版本。

### Added

- **多语言静态依赖分析**：Java 与 C/C++（C 与 C++ 共用同一套 SPI 链）。
- **16 类依赖关系**：Contain / Import / Extend / Implement / Friend / Call / Create / Assign / Use / Capture / TypeArg / Parameter / Return / Throw / Annotation / Cast，附 `Mores` 细粒度元数据。
- **五阶段流水线**：Collector → Binder → Extractor → Linker → NoiseFilter，Collector / Extractor 文件级并行。
- **三段式动作解析**：NodeContextResolver → ExpressionSegmenter → ChainResolver，含继承链回溯、重载打分、泛型元素传播与断链兜底。
- **Java 能力**：record（组件/访问器/规范构造器/紧凑构造器）、sealed permits、switch 箭头块、instanceof 类型模式、文本块、匿名类/Lambda/方法引用；Lombok 常用注解合成（`@Data` / `@Builder` / `@Slf4j` / `@Getter` / `@Setter` / `@Accessors(chain=true)` 等）。
- **C/C++ 能力**：声明/定义双元素与 `ImplLink` 配对、条件编译全分支保留、函数指针字段（方法槽 + 间接调用）、命名空间/模板/运算符重载、友元。
- **CLI**：`-lang` / `-path` / `-level` / `-jobs` / `-filter` / `-exclude` / `-out-dir` / `-strict` / `-profile` / `-version`；输出 JSONL、运行概览与文件级耗时 profile。
- **测试体系**：collector / resolver / extractor 三层单测 + e2e 黄金回归。
- **发布物**：linux（amd64/arm64）、macOS（amd64/arm64）、Windows（amd64）预编译二进制，附 `checksums.txt`。
- 项目采用 MIT License 开源。

### Known Limitations

- Go 语言仅保留 `LangGo` 常量，`x/go/` 尚未实现。
- Java `var` 局部变量不推断类型，相关接收者的 CALL/USE 目标可能缺失。
- Lombok `@SuperBuilder` 的继承 Builder 层级、`@UtilityClass`、`@With` 生成的拷贝方法未合成。
- C/C++ 预处理器宏不展开；条件编译保留全部分支。
- 外部/基本类型关系按 `-level`（LevelBalanced）过滤，属设计行为。
- 跨文件同 FQN 定义按确定性规则选取 primary，其余定义通过 `QN|Kind|Path` 保留。

[Unreleased]: https://github.com/CodMac/arch-lens-dep-analyzer/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/CodMac/arch-lens-dep-analyzer/releases/tag/v0.1.0
