// 命名空间定义在独立头文件：使用方文件自身不含 namespace，
// 必须依赖 using namespace 才能解析 db::X。
namespace caffe { namespace db {

class Transaction {
 public:
  void Put();
  void Commit();
};

class DB {
 public:
  void Open();
  void Close();
  Transaction* NewTransaction();
};

enum Mode { READ, WRITE, NEW };

DB* GetDB(char* backend);
DB* GetDB(const char* backend);

} }
