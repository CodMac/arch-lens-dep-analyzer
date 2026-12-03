// using namespace 引入命名空间后，相对限定名 db::X 应解析到 caffe::db::X；
// boost::scoped_ptr 解包后成员调用应命中内层 db::DB / db::Transaction。
#include "db.hpp"

#if defined(USE_LEVELDB) && defined(USE_LMDB)
using namespace caffe;

void use_using_ns(const char* backend) {
  db::DB* p = db::GetDB(backend);
  p->Open();
  p->Close();
  (void)db::NEW;
}

void use_scoped_ptr(const char* backend) {
  boost::scoped_ptr<db::DB> p(db::GetDB(backend));
  p->Open();
  boost::scoped_ptr<db::Transaction> txn(p->NewTransaction());
  txn->Put();
  txn->Commit();
}
#endif
