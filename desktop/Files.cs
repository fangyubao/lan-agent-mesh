using System;
using System.IO;
using System.Linq;
using System.Text;
using System.Collections.Generic;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using IOPath = System.IO.Path;

partial class Desk {
 // Public DTO fields are populated by JavaScriptSerializer.
#pragma warning disable 0649
 public class Member { public string agent_id,node_id; }
 public class Chat {
  public string id,goal,status;
  public Member[] participants;
  public bool Has(string node,string agent=null){
   return participants.Any(p=>p.node_id==node&&(agent==null||p.agent_id==agent));
  }
 }
 public class Chats { public Chat[] threads; }
 public class Entry {
  public string id,name,peer_id,modified,disk;
  public bool is_dir,editable;
  public long size;
 }
 public class PageData { public Entry[] items; public bool more; public string content; }
#pragma warning restore 0649
 readonly DockPanel filesView=new DockPanel{Margin=new Thickness(26,20,26,22),Visibility=Visibility.Collapsed};
 readonly StackPanel devices=new StackPanel(), agentTabs=Row(), chatTabs=Row(), rows=new StackPanel();
 readonly ScrollViewer rowScroll=new ScrollViewer{VerticalScrollBarVisibility=ScrollBarVisibility.Auto};
 UIElement[] topologyView;
 TextBlock fileHeading,breadcrumb,hint;
 Button shareButton,upButton;
 Chat[] threads=new Chat[0];
 string fileAgent="",chatId="",grantId="",grantName="",relative="",disk="";
 int navigation,chatLoad;
 bool browsing { get{return filesView.Visibility==Visibility.Visible;} }
 bool localFiles { get{return selected==graph.self;} }
 Chat currentChat { get{return threads.FirstOrDefault(t=>t.id==chatId);} }
 Device device { get{return graph.nodes.FirstOrDefault(n=>n.node_id==selected);} }

 static ScrollViewer TabStrip(StackPanel tabs){
  return new ScrollViewer{Content=tabs,HorizontalScrollBarVisibility=ScrollBarVisibility.Auto,VerticalScrollBarVisibility=ScrollBarVisibility.Disabled};
 }
 static Button FileTab(string title,string tip,bool active,Action click){
  var b=Btn("",click,active);
  var text=T(title,13,active?white:ink,true);text.MaxWidth=200;b.Content=text;
  b.ToolTip=tip;b.Padding=new Thickness(13,6,13,6);b.MinHeight=33;
  return Pad(b,0,0,7,0);
 }
 void BuildBrowser(){
  var side=new DockPanel();
  DockTo(side,Pad(T("设备节点",14,muted,true),4,0,0,14),Dock.Top);
  DockTo(side,Pad(Btn("返回网络拓扑",BackToMap),0,12,0,0),Dock.Bottom);
  side.Children.Add(new ScrollViewer{Content=devices,VerticalScrollBarVisibility=ScrollBarVisibility.Auto});
  var rail=Box(side,white,12,15);rail.Width=221;
  DockTo(filesView,Pad(rail,0,0,16,0),Dock.Left);
  var pane=new DockPanel();
  var title=new DockPanel();
  shareButton=Btn("＋  共享文件夹",ChooseShare,true);
  DockTo(title,shareButton,Dock.Right);
  DockTo(title,Pad(Btn("刷新",async ()=>await ReloadFiles()),0,0,9,0),Dock.Right);
  fileHeading=T("",21,ink,true);title.Children.Add(fileHeading);
  DockTo(pane,Pad(title,0,0,0,16),Dock.Top);
  DockTo(pane,TabStrip(agentTabs),Dock.Top);
  DockTo(pane,Pad(TabStrip(chatTabs),0,9,0,0),Dock.Top);
  var bar=new DockPanel();
  upButton=Btn("上一级",()=>Up());
  DockTo(bar,Pad(upButton,0,0,9,0),Dock.Left);
  DockTo(bar,Pad(Btn("根目录",async ()=>{ClearPath();await LoadFiles();}),0,0,12,0),Dock.Left);
  breadcrumb=T("",13,blue,true);bar.Children.Add(breadcrumb);
  DockTo(pane,Pad(bar,0,14,0,13),Dock.Top);
  hint=T("",12,muted);DockTo(pane,Pad(hint,0,13,0,0),Dock.Bottom);
  var columns=new DockPanel();
  DockTo(columns,Col("大小",90,true),Dock.Right);
  DockTo(columns,Col("修改时间 / 共享范围",190,true),Dock.Right);
  columns.Children.Add(T("名称",12,muted,true));
  DockTo(pane,Box(Pad(columns,13,9,18,9),"#F0F5FB",6),Dock.Top);
  rowScroll.Content=rows;pane.Children.Add(rowScroll);
  filesView.Children.Add(Box(pane,white,12,22));
  var workspace=new Grid();
  shell.Children.Remove(topologyView[2]);
  workspace.Children.Add(topologyView[2]);
  workspace.Children.Add(filesView);
  shell.Children.Add(workspace);
 }
 void BackToMap(){
  navigation++;chatLoad++;filesView.Visibility=Visibility.Collapsed;
  foreach(var e in topologyView)e.Visibility=Visibility.Visible;
  if(graph!=null)Draw();
 }
 void ClearPath(){disk=relative=grantId=grantName="";}
 async void OpenFiles(string node){
  if(graph==null){Warn("请等待本机服务启动。");return;}
  foreach(var e in topologyView)e.Visibility=Visibility.Collapsed;
  filesView.Visibility=Visibility.Visible;
  selected=node??graph.self;
  ClearPath();fileAgent=chatId="";
  DrawFileTabs();
  await LoadFiles();
 }
 async void SwitchNode(string node){
  selected=node;ClearPath();DrawFileTabs();await LoadFiles();
 }
 void DrawFileTabs(){
  if(!browsing)return;
  devices.Children.Clear();
  foreach(var n in graph.nodes){
   var item=new StackPanel();
   var head=new DockPanel();
   DockTo(head,Pad(Dot(n.online?green:"#A5B5C8"),0,0,8,0),Dock.Left);
   head.Children.Add(T(n.name,14,n.node_id==selected?blue:ink,true));item.Children.Add(head);
   item.Children.Add(Pad(T(Route(n),12,muted),16,4,0,0));
   var frame=Pad(Box(item,n.node_id==selected?"#EAF2FF":white,8,11),0,0,0,5);
   frame.ToolTip=n.node_id;frame.Cursor=Cursors.Hand;
   frame.MouseLeftButtonUp+=(s,e)=>SwitchNode(n.node_id);
   devices.Children.Add(frame);
  }
  fileHeading.Text=(device==null?"设备不可用":device.name)+"   /   文件浏览器";
  agentTabs.Children.Clear();chatTabs.Children.Clear();
  agentTabs.Children.Add(FileTab("设备文件","本机磁盘或对方授权的目录",fileAgent=="",()=>{chatLoad++;fileAgent=chatId="";SwitchNode(selected);}));
  var self=graph.nodes.First(n=>n.node_id==graph.self);
  foreach(var a in self.agents.OrderByDescending(a=>a.online)){
   agentTabs.Children.Add(FileTab((String.IsNullOrEmpty(a.name)?a.id:a.name)+(a.online?"":" · 离线"),"本机 Agent    "+a.id,fileAgent==a.id,async ()=>{
    fileAgent=a.id;chatId="";ClearPath();await ReloadFiles();
   }));
  }
  if(fileAgent=="")return;
  chatTabs.Children.Add(Pad(T("聊天",12,muted,true),1,0,13,0));
  foreach(var t in threads.Where(v=>v.Has(graph.self,fileAgent))){
   var title=t.goal+(t.status=="active"?"":t.status=="paused"?"  ·  已暂停":t.status=="resolved"?"  ·  已完成":"  ·  已取消");
   chatTabs.Children.Add(FileTab(title,t.goal+"\n"+t.id,chatId==t.id,()=>{
    chatLoad++;chatId=t.id;SwitchNode(selected);
   }));
  }
  if(chatTabs.Children.Count==1)chatTabs.Children.Add(T("此 Agent 暂无 Mesh 聊天",13,muted));
 }
 static V Decode<V>(string raw){return new JavaScriptSerializer{MaxJsonLength=8388608}.Deserialize<V>(raw);}
 static string Request(object q){return Cli("files",new JavaScriptSerializer().Serialize(q));}
 async Task ReloadFiles(){
  int ticket=++chatLoad;
  if(fileAgent!=""){
   navigation++;rows.Children.Clear();DrawFileTabs();shareButton.IsEnabled=false;
   hint.Text="正在读取 Mesh 聊天…";
   try{
    var data=await Task.Run(()=>Decode<Chats>(Cli("files threads")));
    if(ticket!=chatLoad||!browsing)return;
    threads=data.threads??new Chat[0];
    var list=threads.Where(t=>t.Has(graph.self,fileAgent)).ToArray();
    var first=list.FirstOrDefault(t=>t.id==chatId)??list.FirstOrDefault(t=>t.status=="active")??list.FirstOrDefault();
    if(first==null||first.id!=chatId)ClearPath();chatId=first==null?"":first.id;
   }catch(Exception ex){if(ticket==chatLoad)hint.Text=ex.Message;return;}
  }
  DrawFileTabs();await LoadFiles();
 }
 async void Up(){
  if(disk!=""){
   var parent=Directory.GetParent(disk);
   disk=parent==null?"":parent.FullName;
  }else if(relative!=""){
   int pos=relative.LastIndexOf('/');relative=pos<0?"":relative.Substring(0,pos);
  }else ClearPath();
  await LoadFiles();
 }
 static string FileSize(long n){
  if(n<1024)return n+" B";
  double v=n/1024.0;
  if(v<1024)return v.ToString("0.#")+" KB";
  if(v<1048576)return (v/1024).ToString("0.#")+" MB";
  return (v/1048576).ToString("0.#")+" GB";
 }
 static PageData DiskPage(string path,int offset){
  var data=new DirectoryInfo(path).EnumerateFileSystemInfos()
   .OrderByDescending(f=>f is DirectoryInfo).ThenBy(f=>f.Name,StringComparer.CurrentCultureIgnoreCase)
   .Skip(offset).Take(251).ToList();
  var page=new List<Entry>();
  foreach(var f in data.Take(250)){
   try{
    var file=f as FileInfo;
    page.Add(new Entry{name=f.Name,is_dir=file==null,size=file==null?0:file.Length,disk=f.FullName,modified=f.LastWriteTime.ToString("yyyy-MM-dd HH:mm")});
   }catch(IOException){}catch(UnauthorizedAccessException){}
  }
  return new PageData{items=page.ToArray(),more=data.Count>250};
 }
 static string DiskPreview(string path){
  using(var f=File.OpenRead(path)){
   if(f.Length>262144)throw new Exception("只支持预览 256 KiB 以内的文本。");
   byte[] data=new byte[262145];int n=0,k;
   while(n<data.Length&&(k=f.Read(data,n,data.Length-n))>0)n+=k;
   if(n==data.Length||Array.IndexOf(data,(byte)0,0,n)>=0)throw new Exception("只支持预览 256 KiB 以内的 UTF-8 文本。");
   return new UTF8Encoding(false,true).GetString(data,0,n);
  }
 }
 static TextBlock Col(string title,double width,bool bold=false){
  var t=T(title,12,muted,bold);t.Width=width;t.ToolTip=title;return t;
 }
 object Query(string op,string path,int offset=0){
  return new{op,node_id=selected,agent_id=fileAgent,thread_id=chatId,id=grantId,path,offset};
 }
 string DeviceName(string id){
  var n=graph.nodes.FirstOrDefault(x=>x.node_id==id);
  return n==null?id:n.name;
 }
 void AddRow(Entry entry){
  var row=new DockPanel{Height=45};
  var details=entry.modified??"";
  if(entry.modified!=null&&entry.disk==null){
   DateTime when;if(DateTime.TryParse(details,out when))details=when.ToLocalTime().ToString("yyyy-MM-dd HH:mm");
  }
  if(entry.editable&&localFiles)details=String.IsNullOrEmpty(entry.peer_id)?"仅本机":"共享给 "+DeviceName(entry.peer_id);
  else if(entry.id!=null)details=localFiles?"本机 MCP 目录":"对方授权 · 只读";
  if(entry.editable&&localFiles){
   var remove=Btn("取消共享",()=>RemoveShare(entry));remove.Padding=new Thickness(5,3,5,3);
   remove.FontSize=12;remove.MinHeight=26;remove.VerticalAlignment=VerticalAlignment.Center;
   DockTo(row,remove,Dock.Right);
  }else DockTo(row,Col(entry.is_dir?"—":FileSize(entry.size),90),Dock.Right);
  DockTo(row,Col(details,190),Dock.Right);
  DockTo(row,Pad(Glyph(entry.is_dir?(entry.disk!=null&&disk==""?"\uEDA2":"\uE8B7"):"\uE8A5",18,entry.is_dir?blue:muted),1,0,11,0),Dock.Left);
  var name=T(entry.name,14,ink,entry.is_dir);name.ToolTip=entry.name+(entry.id==null?"":"   ·   "+entry.id);row.Children.Add(name);
  var tile=Box(Pad(row,12,0,18,0),white,6);
  tile.Cursor=Cursors.Hand;
  tile.MouseEnter+=(s,e)=>tile.Background=C("#F1F6FE");
  tile.MouseLeave+=(s,e)=>tile.Background=C(white);
  tile.MouseLeftButtonUp+=(s,e)=>OpenEntry(entry);
  rows.Children.Add(tile);
 }
 async void OpenEntry(Entry entry){
  string next=relative==""?entry.name:relative+"/"+entry.name;
  if(entry.is_dir){
   if(entry.disk!=null&&localFiles)disk=entry.disk;
   else if(grantId==""){grantId=entry.id;grantName=entry.name;}
   else relative=next;
   await LoadFiles();return;
  }
  int ticket=++navigation;
  try{
   var q=Query("read",next);
   string content=entry.disk!=null&&localFiles?await Task.Run(()=>DiskPreview(entry.disk)):await Task.Run(()=>Decode<PageData>(Request(q)).content);
   if(ticket!=navigation)return;
   var box=new TextBox{Text=content??"",IsReadOnly=true,FontFamily=new FontFamily("Consolas"),Padding=new Thickness(18),FontSize=14,HorizontalScrollBarVisibility=ScrollBarVisibility.Auto,VerticalScrollBarVisibility=ScrollBarVisibility.Auto};
   new Window{Owner=this,Title=entry.name+"   ·   只读预览",Width=760,Height=520,WindowStartupLocation=WindowStartupLocation.CenterOwner,Content=box}.ShowDialog();
  }catch(Exception){if(ticket==navigation)Warn("无法读取此文件。支持预览 256 KiB 以内的 UTF-8 文本，请检查共享权限和节点状态。");}
 }
 async Task LoadFiles(int offset=0){
  int ticket=++navigation;
  if(offset==0){rows.Children.Clear();rowScroll.ScrollToTop();}
  var chat=currentChat;
  bool root=disk==""&&grantId=="";
  upButton.IsEnabled=!root;
  shareButton.Visibility=localFiles?Visibility.Visible:Visibility.Collapsed;
  shareButton.IsEnabled=localFiles&&(fileAgent==""||(chat!=null&&chat.status=="active"));
  breadcrumb.Text=disk!=""?disk:grantId!=""?grantName+(relative==""?"":" / "+relative.Replace("/"," / ")):fileAgent!=""?"聊天共享文件夹":localFiles?"本机磁盘与共享文件夹":"设备共享文件夹";
  breadcrumb.ToolTip=breadcrumb.Text;
  hint.ToolTip=null;hint.Text="正在读取…";
  if(device==null||!device.online||device.route=="indirect"){
   hint.Text=device!=null&&device.route=="indirect"?"请先与此设备直接配对。":"设备离线，重新连接后请刷新。";return;
  }
  if(fileAgent!=""&&chat==null){hint.Text="请先用此 Agent 发起或加入 Mesh 聊天。";return;}
  if(!localFiles&&chat!=null&&(!chat.Has(selected)||chat.status!="active")){
   hint.Text="只有参与此聊天的设备可在聊天进行中查看共享。";return;
  }
  try{
   if(localFiles&&fileAgent==""&&root&&offset==0){
    foreach(var d in DriveInfo.GetDrives()){
     if(d.DriveType==DriveType.Fixed||d.DriveType==DriveType.Removable)
      AddRow(new Entry{disk=d.Name,name=d.Name,is_dir=true,modified="本机磁盘 · 未对外开放"});
    }
   }
   var q=Query("list",relative,offset);
   var path=disk;
   PageData page=path!=""?await Task.Run(()=>DiskPage(path,offset)):await Task.Run(()=>Decode<PageData>(Request(q)));
   if(ticket!=navigation)return;
   foreach(var item in page.items??new Entry[0])AddRow(item);
   int total=rows.Children.Count;
   if(page.more){
    Button more=null;
    more=Btn("加载更多",async ()=>{rows.Children.Remove(more);await LoadFiles(offset+250);});
    rows.Children.Add(more);
   }
   if(total==0)rows.Children.Add(Pad(T(root?(localFiles?"暂无共享，点击右上角添加文件夹。":"对方尚未向本机共享文件夹。"):"此文件夹为空。",14,muted),14,30,0,0));
   hint.Text=total+" 项    ·    "+(localFiles?"磁盘仅本机可见，只有明确授权的文件夹才会共享。":"只读访问    ·    仅显示对方授权给本机的目录。")+"    单击文件预览文本";
  }catch(Exception ex){
   if(ticket!=navigation)return;
   hint.Text=disk!=""?"无法打开目录，请检查访问权限或磁盘状态。":"请确认两端已停止旧版后台服务并启动 Preview 3，目录可用且仍有授权。";
   hint.ToolTip=ex.Message;
  }
 }
 async void ChooseShare(){
  if(!localFiles)return;
  var chat=currentChat;
  StackPanel p;
  var w=Modal(chat==null?"共享本机文件夹":"共享到聊天",chat==null?"对方可浏览此文件夹及子目录，预览小型文本。请选择专用目录。":"仅在此聊天进行中，授权设备上的参与者可以浏览目录和预览文本。\n"+chat.goal,out p);
  var dest=new ComboBox{Height=34,VerticalContentAlignment=VerticalAlignment.Center};
  var peers=graph.nodes.Where(n=>n.node_id!=graph.self&&n.route!="indirect"&&(chat==null||chat.Has(n.node_id))).ToArray();
  dest.Items.Add("仅本机");
  foreach(var n in peers)dest.Items.Add(n.name+"   ·   "+n.node_id);
  dest.SelectedIndex=0;Field(p,"允许查看的设备",dest);
  var path=Input(disk!=""&&Directory.GetParent(disk)!=null?disk:"");
  Field(p,"本机文件夹的完整路径",path);
  p.Children.Add(Btn("选择文件夹…",()=>{
   using(var picker=new System.Windows.Forms.FolderBrowserDialog()){
    picker.SelectedPath=path.Text;
    if(picker.ShowDialog()==System.Windows.Forms.DialogResult.OK)path.Text=picker.SelectedPath;
   }
  }));
  var confirm=Btn("确认添加",()=>{},true);
  p.Children.Add(Pad(confirm,0,18,0,0));
  confirm.Click+=async(s,e)=>{
   if(String.IsNullOrWhiteSpace(path.Text)){Warn("请先选择文件夹。");return;}
   string peer=dest.SelectedIndex>0?peers[dest.SelectedIndex-1].node_id:"";
   var q=new{op="add",peer_id=peer,thread_id=chatId,agent_id=fileAgent,root=path.Text};
   try{
    confirm.IsEnabled=false;
    await Task.Run(()=>Request(q));
    w.DialogResult=true;
   }catch(Exception ex){Warn("添加失败。请选择独立的子目录，检查配对和聊天状态。\n"+ex.Message);confirm.IsEnabled=true;}
  };
  if(w.ShowDialog()==true){ClearPath();await LoadFiles();}
 }
 async void RemoveShare(Entry item){
  if(!localFiles||!item.editable)return;
  if(MessageBox.Show(this,"停止共享 "+item.name+"？本机文件会保留。","取消共享",MessageBoxButton.OKCancel)!=MessageBoxResult.OK)return;
  try{await Task.Run(()=>Request(new{op="remove",id=item.id}));await LoadFiles();}
  catch(Exception ex){Warn(ex.Message);}
 }
}
