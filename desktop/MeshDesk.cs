using System;
using System.Collections.Generic;
using System.Linq;
using System.IO;
using System.Net;
using System.Text;
using System.Diagnostics;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Shapes;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using System.Windows.Input;
using IOPath=System.IO.Path;

[assembly: System.Reflection.AssemblyTitle("LAN Agent Mesh")]
[assembly: System.Reflection.AssemblyProduct("LAN Agent Mesh")]
[assembly: System.Reflection.AssemblyVersion("0.4.0.0")]
[assembly: System.Reflection.AssemblyFileVersion("0.4.0.0")]

public class Agent {
 public string id,name,runtime;
 public bool online;
 public string[] capabilities;
}
public class Device {
 public string node_id,name,route;
 public bool online;
 public string[] path,links;
 public Agent[] agents;
}
public class Graph {
 public string self;
 public bool sharing;
 public Device[] nodes;
}
partial class Desk : Window {
 static string folder=AppDomain.CurrentDomain.BaseDirectory;
 static string exe=IOPath.Combine(folder,"mesh-daemon-windows-amd64.exe");
 static string config=IOPath.GetFullPath(Environment.GetEnvironmentVariable("MESH_CONFIG")??IOPath.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData),"LANAgentMesh","config.json"));

 JavaScriptSerializer json=new JavaScriptSerializer{MaxJsonLength=8388608};
 const string ink="#172942",muted="#62748A",blue="#175EDD",green="#008563",white="#FFFFFF",line="#DCE4ED",light="#F5F8FC";
 Graph graph;
 string selected,previous;
 bool busy,exiting;
 Process ownedDaemon;
 TextBlock lifetime;
 void ExitNow(){
  exiting=true;
  Close();
 }
 protected override void OnClosing(System.ComponentModel.CancelEventArgs e){
  base.OnClosing(e);
  if(!exiting){
   e.Cancel=true;
   WindowState=WindowState.Minimized;
  }
 }
 protected override void OnClosed(EventArgs e){
  exiting=true;
  ticker.Stop();
  navigation++;chatLoad++;
  if(ownedDaemon!=null){
   try{
    ownedDaemon.StandardInput.Close();
    if(!ownedDaemon.WaitForExit(5000))ownedDaemon.Kill();
   }catch(InvalidOperationException){}catch(IOException){}
   finally{ownedDaemon.Dispose();ownedDaemon=null;}
  }
  base.OnClosed(e);
 }
 Canvas board=new Canvas();
 StackPanel inspect=new StackPanel();
 TextBlock summary,stamp;
 Button add,invite;
 DockPanel shell=new DockPanel();
 DispatcherTimer ticker=new DispatcherTimer{Interval=TimeSpan.FromSeconds(3)};
 static Brush C(string h){return (Brush)new BrushConverter().ConvertFromString(h);}
 static TextBlock T(string text,double size,string color=ink,bool bold=false){
  return new TextBlock{Text=text,FontSize=size,Foreground=C(color),FontWeight=bold?FontWeights.SemiBold:FontWeights.Normal,VerticalAlignment=VerticalAlignment.Center,TextTrimming=TextTrimming.CharacterEllipsis};
 }
 static T1 Pad<T1>(T1 el,double l,double t,double r,double b) where T1:FrameworkElement{el.Margin=new Thickness(l,t,r,b);return el;}
 static StackPanel Row(){return new StackPanel{Orientation=Orientation.Horizontal};}
 static Border Box(UIElement el,string color,double radius=10,double pad=0){
  return new Border{Child=el,Background=C(color),CornerRadius=new CornerRadius(radius),Padding=new Thickness(pad)};
 }
 static Button Btn(string title,Action action,bool primary=false){
  var btn=new Button{Content=title,Cursor=Cursors.Hand,Background=C(primary?blue:white),Foreground=C(primary?white:ink),BorderBrush=C(primary?blue:line),Padding=new Thickness(15,8,15,8),FontSize=13,FontWeight=FontWeights.SemiBold,MinHeight=36};
  var root=new FrameworkElementFactory(typeof(Border));
  root.SetValue(Border.CornerRadiusProperty,new CornerRadius(7));
  root.SetValue(Border.BorderThicknessProperty,new Thickness(1));
  root.SetValue(Border.BorderBrushProperty,new TemplateBindingExtension(Button.BorderBrushProperty));
  root.SetValue(Border.BackgroundProperty,new TemplateBindingExtension(Button.BackgroundProperty));
  root.SetValue(Border.PaddingProperty,new TemplateBindingExtension(Button.PaddingProperty));
  var body=new FrameworkElementFactory(typeof(ContentPresenter));
  body.SetValue(ContentPresenter.HorizontalAlignmentProperty,HorizontalAlignment.Center);
  body.SetValue(ContentPresenter.VerticalAlignmentProperty,VerticalAlignment.Center);
  root.AppendChild(body);
  btn.Template=new ControlTemplate(typeof(Button)){VisualTree=root};
  btn.MouseEnter+=(s,e)=>btn.Background=C(primary?"#1048AF":"#EAF2FF");
  btn.MouseLeave+=(s,e)=>btn.Background=C(primary?blue:white);
  btn.Click+=(s,e)=>{try{action();}catch(Exception ex){Warn(ex.Message);}};
  btn.IsEnabledChanged+=(s,e)=>btn.Opacity=btn.IsEnabled?1:.45;
  return btn;
 }
 static void Warn(string s){MessageBox.Show(s,"LAN Agent Mesh",MessageBoxButton.OK,MessageBoxImage.Information);}
 static void DockTo(DockPanel panel,UIElement el,Dock dock){DockPanel.SetDock(el,dock);panel.Children.Add(el);}
 static Ellipse Dot(string color,double size=8){return new Ellipse{Fill=C(color),Height=size,Width=size,VerticalAlignment=VerticalAlignment.Center};}
 static ProcessStartInfo Command(string args){
  var ps=new ProcessStartInfo(exe,args){UseShellExecute=false,CreateNoWindow=true,WorkingDirectory=folder};
  ps.EnvironmentVariables["MESH_CONFIG"]=config;
  foreach(var k in new[]{"MESH_LOCAL_TOKEN","MESH_DAEMON_URL","MESH_CA_FILE","MESH_AGENT_ID"})ps.EnvironmentVariables.Remove(k);
  return ps;
 }
 static string Cli(string args,string input=""){
  var ps=Command(args);
  ps.RedirectStandardInput=ps.RedirectStandardOutput=ps.RedirectStandardError=true;
  ps.StandardOutputEncoding=ps.StandardErrorEncoding=Encoding.UTF8;
  using(var p=Process.Start(ps)){
   var data=p.StandardOutput.ReadToEndAsync();var err=p.StandardError.ReadToEndAsync();
   var bytes=Encoding.UTF8.GetBytes(input+"\n");p.StandardInput.BaseStream.Write(bytes,0,bytes.Length);p.StandardInput.Close();
   if(!p.WaitForExit(18000)){p.Kill();throw new Exception("操作超时，请检查节点地址。");}
   if(p.ExitCode!=0)throw new Exception(err.Result.Trim());
   return data.Result.Trim();
  }
 }
 static TextBox Input(string val,bool multi=false){
  return new TextBox{Text=val,FontSize=14,Height=multi?108:38,VerticalContentAlignment=VerticalAlignment.Center,TextWrapping=multi?TextWrapping.Wrap:TextWrapping.NoWrap,VerticalScrollBarVisibility=multi?ScrollBarVisibility.Auto:ScrollBarVisibility.Hidden,BorderBrush=C("#BBCADA"),Padding=new Thickness(9,4,9,4)};
 }
 Window Modal(string title,string hint,out StackPanel content){
  content=new StackPanel{Margin=new Thickness(26)};
  var w=new Window{Title="LAN Agent Mesh",Width=500,SizeToContent=SizeToContent.Height,Owner=this,Content=content,WindowStartupLocation=WindowStartupLocation.CenterOwner,ResizeMode=ResizeMode.NoResize,FontFamily=FontFamily};
  content.Children.Add(T(title,21,ink,true));
  var p=Pad(T(hint,13,muted),0,9,0,18);p.TextWrapping=TextWrapping.Wrap;p.LineHeight=22;
  content.Children.Add(p);
  return w;
 }
 static void Field(StackPanel panel,string title,Control box){
  panel.Children.Add(Pad(T(title,13,ink,true),0,3,0,7));panel.Children.Add(Pad(box,0,0,0,14));
 }
 void Profile(){
  StackPanel panel;
  var modal=Modal("节点配置","当前配置    "+config+"\n切换会在新窗口打开。点击 × 最小化，彻底退出会停止此窗口启动的服务。新节点请使用不同端口。",out panel);
  Action<string> open=file=>{
    var ps=new ProcessStartInfo(System.Reflection.Assembly.GetExecutingAssembly().Location){UseShellExecute=false};
    ps.EnvironmentVariables["MESH_CONFIG"]=file;
    Process.Start(ps);modal.Close();
  };
  panel.Children.Add(Pad(Btn("打开已有配置",()=>{
    var pick=new Microsoft.Win32.OpenFileDialog{Filter="Mesh 配置|*.json"};
    if(pick.ShowDialog()==true)open(pick.FileName);
  }),0,0,0,12));
  panel.Children.Add(Btn("新建独立节点",()=>{
    var pick=new Microsoft.Win32.SaveFileDialog{Filter="Mesh 配置|*.json",FileName="mesh-new.json",OverwritePrompt=false};
    if(pick.ShowDialog()==true){if(File.Exists(pick.FileName))throw new Exception("请选择新文件名。");open(pick.FileName);}
  },true));
  modal.ShowDialog();
 }
 bool Setup(){
  StackPanel p;
  var w=Modal("创建本机节点","选择要监听的局域网 IPv4 地址。配对后，网络中的其他节点可看到设备名、Agent 名称、运行环境与能力。仅连接信任的设备。",out p);
  var name=Input(Environment.MachineName);Field(p,"设备名称",name);
  var ips=new ComboBox{IsEditable=true,Height=36,VerticalContentAlignment=VerticalAlignment.Center,FontSize=14};
  foreach(var nic in System.Net.NetworkInformation.NetworkInterface.GetAllNetworkInterfaces()){
   if(nic.OperationalStatus!=System.Net.NetworkInformation.OperationalStatus.Up)continue;
   foreach(var a in nic.GetIPProperties().UnicastAddresses){
    var x=a.Address.GetAddressBytes();
    if(x.Length==4&&(x[0]==10||x[0]==192&&x[1]==168||x[0]==172&&x[1]>=16&&x[1]<=31))ips.Items.Add(a.Address.ToString());
   }
  }
  ips.Items.Add("127.0.0.1");ips.SelectedIndex=0;
  Field(p,"监听地址   ·   127.0.0.1 仅供本机使用",ips);
  var port=Input("47831");Field(p,"HTTPS 端口",port);
  p.Children.Add(Btn("生成证书并启动",()=>{
    IPAddress ip;int n;
    if(!IPAddress.TryParse(ips.Text,out ip)||!Int32.TryParse(port.Text,out n)||name.Text.Contains("\"")||name.Text.Contains("\\")||name.Text.Trim().Length==0)throw new Exception("请检查名称、地址与端口。");
    Cli("setup -ip "+ip+" -port "+n+" -name \""+name.Text.Trim()+"\"");w.DialogResult=true;
  },true));
  return w.ShowDialog()==true;
 }
 void Invite(){
  StackPanel p;
  var w=Modal("邀请设备","在另一台设备的「添加设备」中粘贴下方邀请串。仅限一台设备，10 分钟有效。再次生成会让之前的邀请失效，请通过可信渠道传递。",out p);
  var data=Input(Cli("device invite"),true);data.IsReadOnly=true;
  Field(p,"本机邀请串",data);
  p.Children.Add(Btn("复制邀请串",()=>{Clipboard.SetText(data.Text);w.Close();},true));w.ShowDialog();
 }
 void Join(){
  StackPanel p;
  var w=Modal("添加设备","请在可访问的目标设备上点击「邀请设备」，或运行 device invite。确认邀请来自可信设备后再连接。",out p);
  var code=Input("",true);Field(p,"粘贴邀请串",code);
  var btn=Btn("配对并加入网络",()=>{},true);p.Children.Add(btn);
  btn.Click+=async (o,e)=>{
   try{
    btn.IsEnabled=false;
    var s=code.Text.Trim();if(!s.StartsWith("mesh1."))throw new Exception("请粘贴完整的 mesh1. 邀请串。");
    await Task.Run(()=>Cli("device add",s));w.Close();previous=null;RefreshGraph();
   }catch(Exception ex){Warn("配对失败，请检查网络、邀请有效期及重复设备。\n"+ex.Message);}
   finally{btn.IsEnabled=true;}
  };
  w.ShowDialog();
 }
 // Treat paths as data, even for profiles named with quotes or metacharacters.
 static string Literal(string value){
  if(value.IndexOfAny(new[]{'\r','\n','\0','\u2018','\u2019','\u201a','\u201b'})>=0)
   throw new Exception("路径或节点 ID 中有不支持的字符，请换用普通引号或不带引号的名称。");
  return "'"+value.Replace("'","''")+"'";
 }
 static string ConnectionPrompt(string node){
  var helper=IOPath.Combine(folder,"MeshConnect.exe");
  if(!File.Exists(helper))throw new Exception("缺少 MeshConnect.exe，请重新安装，或完整解压便携版。");
  return String.Join("\r\n",new[]{
   "请将当前项目里的你接入本机 LAN Agent Mesh，直接完成安装、连接和验证。目标节点为 "+Literal(node)+"。只处理当前项目，不读取或输出令牌，不改其他项目。",
   "",
   "先检查当前宿主已有的 Mesh 工具和项目配置。如果已连接到目标节点，复用本项目的 Agent ID，直接验证，不重复安装。如果绑定的是别的节点，保留原配置并告知我冲突。",
   "",
   "未接入时，在本机 Windows 项目根目录用 PowerShell 执行下列命令。把 HOST 换成当前宿主的短名，例如 codex、claude、cursor 或 workbuddy。助手会复用已有程序，缺失时从 GitHub 正式版 fangyubao/lan-agent-mesh 获取并校验所需客户端。",
   "",
   "& "+Literal(helper)+" -config "+Literal(config)+" -node "+Literal(node)+" -client HOST -project .",
   "",
   "按返回的 binding 继续。created 或 unchanged 表示项目已有配置。merge_required 或 host_setup_required 时，请用返回的 mcpServers.lan_mesh 按宿主格式合并到本项目，保留已有条目和环境变量，不提交本地配置。若只能全局安装，先征求我的同意。",
   "",
   "加载或刷新 MCP，用 mesh_node_info 核对节点，再用 mesh_agents_list 确认本项目的 agent_id 在线。成功后只报告节点、Agent ID 和连接状态。若需重开会话、缺少执行权限或无法访问本机，请说明卡在哪一步，不要把写入配置当成已连接。"
  });
 }
 void Register(){
  var prompt=ConnectionPrompt(graph.self);
  StackPanel p;
  var w=Modal("接入本机 Agent","",out p);
  w.Width=Math.Min(650,SystemParameters.WorkArea.Width-30);
  var status=(TextBlock)p.Children[1];
  var output=Input(prompt,true);
  output.IsReadOnly=true;output.Height=Math.Max(110,Math.Min(395,SystemParameters.WorkArea.Height-274));
  output.VerticalContentAlignment=VerticalAlignment.Top;
  output.Padding=new Thickness(13);output.Background=C(light);output.Foreground=C(ink);
  output.FontSize=13;output.IsReadOnlyCaretVisible=true;
  p.Children.Add(output);
  Action copy=()=>{
   try{
    Clipboard.SetText(prompt);
    status.Text="已复制提示词。粘贴到要接入的项目聊天里，发送即可。";
    status.Foreground=C(green);
   }catch(System.Runtime.InteropServices.ExternalException){
    status.Text="剪贴板正忙，请点击下方按钮重试，或选中提示词按 Ctrl+C。";
    status.Foreground=C(muted);output.Focus();output.SelectAll();
   }
  };
  p.Children.Add(Pad(Btn("复制提示词",copy,true),0,16,0,0));
  copy();w.ShowDialog();
 }
 static string Route(Device n){
  switch(n.route){case "local":return "本机";case "direct":return "已直连";case "peer_poll":return "已配对 · 轮询";case "indirect":return "间接可见";default:return "离线";}
 }
 static TextBlock Glyph(string glyph,double size,string color){
  var x=T(glyph,size,color);x.FontFamily=new FontFamily("Segoe MDL2 Assets");return x;
 }
 static void Put(Canvas c,UIElement e,double x,double y){Canvas.SetLeft(e,x);Canvas.SetTop(e,y);c.Children.Add(e);}
 static Border Label(string s,string fg,string bg){return Box(Pad(T(s,11,fg,true),8,4,8,4),bg,5);}
 void Draw(){
  var nodes=graph.nodes;
  var here=nodes.FirstOrDefault(n=>n.node_id==selected)??nodes[0];if(!browsing)selected=here.node_id;
  summary.Text=nodes.Count(n=>n.online)+" 台在线设备     /     "+nodes.Sum(n=>n.agents.Count(a=>a.online))+" 个在线 Agent     /     "+nodes.Count(n=>!n.online)+" 台离线";
  invite.IsEnabled=add.IsEnabled=graph.sharing;
  board.Children.Clear();
  const double width=212,dx=266;
  var points=new Dictionary<string,Point>();
  var blocks=new Dictionary<string,Border>();
  var groups=nodes.GroupBy(n=>n.path.Length).OrderBy(g=>g.Key).ToList();
  double max=Math.Max(370,groups.Max(g=>g.Sum(n=>105+Math.Max(1,n.agents.Length)*30)));
  board.Width=groups.Count*dx+20;board.Height=max+94;
  int col=0;
  foreach(var g in groups){
   double x=32+dx*col;
   string heading=col==0?"本机节点":col==1?"相邻设备":(col+" 跳 · 间接可见");
   Put(board,T(heading+"   "+g.Count(),12,muted,true),x,22);
   double y=68+(max-g.Sum(n=>105+Math.Max(1,n.agents.Length)*30))/2;
   foreach(var n in g){
    var card=new StackPanel();
    var header=new DockPanel{Height=44};
    DockTo(header,Pad(Dot(n.online?green:"#A8B2C1"),0,0,10,0),Dock.Right);
    DockTo(header,Pad(Glyph(n.route=="local"?"\uE7F8":"\uE977",17,blue),12,0,9,0),Dock.Left);
    var txt=T(String.IsNullOrEmpty(n.name)?n.node_id:n.name,14,ink,true);txt.ToolTip=n.node_id;header.Children.Add(txt);
    card.Children.Add(Box(header,n.node_id==selected?"#EBF3FF":"#F1F5FA",8));
    if(n.agents.Length==0)card.Children.Add(Pad(T(n.online?"暂无已注册的 Agent":"等待重新连接",12,muted),14,8,0,0));
    foreach(var a in n.agents){
      var row=new DockPanel{Height=30};
      DockTo(row,Pad(T(a.online?"在线":"离线",11,a.online?green:muted),0,0,12,0),Dock.Right);
      DockTo(row,Pad(Glyph("\uE99A",13,a.online?blue:muted),14,0,8,0),Dock.Left);
      var item=T(a.name,13,a.online?ink:muted);item.ToolTip=a.id;row.Children.Add(item);card.Children.Add(row);
    }
    double h=62+Math.Max(1,n.agents.Length)*30;
    Border box=Box(card,white,10,3);box.Width=width;box.Height=h;
    box.BorderBrush=C(n.node_id==selected?blue:"#C6D5E6");box.BorderThickness=new Thickness(n.node_id==selected?2:1);
    box.Cursor=Cursors.Hand;box.MouseLeftButtonUp+=(o,e)=>{selected=n.node_id;Draw();OpenFiles(selected);};
    points[n.node_id]=new Point(x,y+h/2);blocks[n.node_id]=box;
    y+=h+43;
   }
   col++;
  }
  var drawn=new HashSet<string>();
  foreach(var n in nodes){
   var links=(n.links??new string[0]).ToList();
   if(n.path.Length>1)links.Add(n.path[n.path.Length-2]);
   foreach(string id in links){
    if(!points.ContainsKey(id)||id==n.node_id)continue;
    var key=String.CompareOrdinal(id,n.node_id)<0?id+"|"+n.node_id:n.node_id+"|"+id;
    if(!drawn.Add(key))continue;
    var a=points[n.node_id];var b=points[id];
    if(b.X<a.X){var tmp=b;b=a;a=tmp;}
    bool same=b.X==a.X;
    a.X+=width;
    if(same)b.X+=width;
    double mid=same?a.X+34:(a.X+b.X)/2;
    var shape=new System.Windows.Shapes.Path{Stroke=C("#85A6CE"),StrokeThickness=2};
    var fig=new PathFigure{StartPoint=a};
    fig.Segments.Add(new BezierSegment(new Point(mid,a.Y),new Point(mid,b.Y),b,true));
    shape.Data=new PathGeometry(new[]{fig});
    if(!n.online||!nodes.First(v=>v.node_id==id).online)shape.StrokeDashArray=new DoubleCollection{3,4};
    board.Children.Add(shape);
   }
  }
  foreach(var kv in blocks)Put(board,kv.Value,points[kv.Key].X,points[kv.Key].Y-kv.Value.Height/2);
  inspect.Children.Clear();
  inspect.Children.Add(Pad(T("设备详情",13,muted,true),0,0,0,16));
  var status=new DockPanel();
  DockTo(status,Label(Route(here),here.online?green:muted,here.online?"#E0F6EF":"#E9EFF6"),Dock.Right);
  status.Children.Add(T(here.name,19,ink,true));inspect.Children.Add(status);
  var nodeId=Pad(T(here.node_id,12,muted),0,6,0,14);nodeId.ToolTip=here.node_id;inspect.Children.Add(nodeId);
  var route=T(String.Join("   →   ",here.path.Select(id=>{var match=nodes.FirstOrDefault(x=>x.node_id==id);return match==null?id:match.name;})),13,blue,true);
  route.TextWrapping=TextWrapping.Wrap;
  inspect.Children.Add(Box(route,"#EEF5FF",7,12));
  if(here.route=="indirect"||!graph.sharing){
    var note=Pad(T(graph.sharing?"只显示拓扑信息。如需直接通信，请与此设备配对。":"当前配置未启用拓扑共享，请使用 setup 创建新节点。",12,muted),0,10,0,2);
    note.TextWrapping=TextWrapping.Wrap;inspect.Children.Add(note);
  }
  inspect.Children.Add(Pad(T("Agent   /   "+here.agents.Count(a=>a.online)+" 在线",14,ink,true),0,24,0,10));
  foreach(var a in here.agents){
   var info=new StackPanel();
   var bar=new DockPanel();DockTo(bar,Pad(Dot(a.online?green:muted),0,0,8,0),Dock.Left);
   bar.Children.Add(T(a.name,14,ink,true));info.Children.Add(bar);
   var meta=Pad(T(a.id+"   ·   "+a.runtime,12,muted),16,4,0,0);meta.ToolTip=a.id;info.Children.Add(meta);
   if(a.capabilities!=null&&a.capabilities.Length>0){var caps=Pad(T(String.Join(" / ",a.capabilities),12,blue),16,5,0,0);caps.TextWrapping=TextWrapping.Wrap;info.Children.Add(caps);}
   info.ToolTip="点击复制 node_id 和 agent_id";
   var frame=Pad(Box(info,light,7,11),0,0,0,8);frame.Cursor=Cursors.Hand;
   frame.MouseLeftButtonUp+=(o,e)=>{try{Clipboard.SetText(json.Serialize(new{node_id=here.node_id,agent_id=a.id}));stamp.Text="已复制 Agent 地址";}catch(Exception ex){Warn(ex.Message);}};
   inspect.Children.Add(frame);
  }
  if(!here.agents.Any())inspect.Children.Add(Pad(T("等待 Agent 客户端发送心跳",12,muted),0,4,0,8));
  inspect.Children.Add(Pad(Btn("复制节点 ID",()=>Clipboard.SetText(here.node_id)),0,12,0,0));
  if(here.node_id==graph.self)inspect.Children.Add(Pad(Btn("接入本机 Agent",Register,true),0,10,0,0));
 }
 void Build(){
  ShowInTaskbar=true;
  using(var resource=typeof(Desk).Assembly.GetManifestResourceStream("MeshDesk.ico")){
   Icon=BitmapFrame.Create(resource,BitmapCreateOptions.None,BitmapCacheOption.OnLoad);
  }
  Title="LAN Agent Mesh    /    设备与 Agent";Width=1240;Height=760;MinWidth=950;MinHeight=620;WindowStartupLocation=WindowStartupLocation.CenterScreen;
  FontFamily=new FontFamily("Microsoft YaHei UI");Background=C(light);shell.Background=C(light);Content=shell;
  var top=new DockPanel{Margin=new Thickness(26,15,26,15)};
  DockTo(top,Pad(new Image{Source=Icon,Width=34,Height=34},0,0,12,0),Dock.Left);
  DockTo(top,T("LAN Agent Mesh",20,white,true),Dock.Left);
  DockTo(top,Pad(Btn("网络拓扑",BackToMap),24,0,0,0),Dock.Left);
  DockTo(top,Pad(Btn("文件浏览器",()=>OpenFiles(selected)),8,0,0,0),Dock.Left);
  var quit=Btn("彻底退出",ExitNow);
  quit.ToolTip="退出本窗口并停止由它启动的服务，独立运行的服务不受影响";
  DockTo(top,Pad(quit,9,0,0,0),Dock.Right);
  var choose=Btn("节点配置",Profile);
  choose.ToolTip=config;DockTo(top,choose,Dock.Right);
  lifetime=T("0.4.0    ·    × 最小化",12,"#C0D8F4",true);
  DockTo(top,Pad(lifetime,8,0,16,0),Dock.Right);
  top.Children.Add(new Border());
  DockTo(shell,Box(top,"#112743",0),Dock.Top);
  var controls=new DockPanel{Margin=new Thickness(26,20,26,18)};
  add=Btn("＋  添加设备",Join,true);invite=Btn("邀请设备",Invite);add.IsEnabled=invite.IsEnabled=false;
  DockTo(controls,add,Dock.Right);DockTo(controls,Pad(invite,0,0,10,0),Dock.Right);
  DockTo(controls,Pad(Btn("刷新",()=>{previous=null;RefreshGraph();}),0,0,10,0),Dock.Right);
  var heading=new StackPanel();heading.Children.Add(T("网络拓扑",24,ink,true));
  summary=Pad(T("正在读取设备信息…",13,muted),0,4,0,0);heading.Children.Add(summary);controls.Children.Add(heading);
  DockTo(shell,controls,Dock.Top);
  var foot=new DockPanel{Margin=new Thickness(26,14,26,16)};stamp=T("",12,muted);
  DockTo(foot,stamp,Dock.Right);
  foot.Children.Add(T("每 3 秒更新    ·    单击节点浏览文件，右侧可复制 Agent 地址",12,muted));
  DockTo(shell,foot,Dock.Bottom);
  var content=new DockPanel{Margin=new Thickness(26,0,26,0)};
  var side=Box(new ScrollViewer{Content=inspect,VerticalScrollBarVisibility=ScrollBarVisibility.Auto},white,12,20);
  side.Width=300;side.BorderBrush=C(line);side.BorderThickness=new Thickness(1);
  DockTo(content,Pad(side,16,0,0,0),Dock.Right);
  var dots=new DrawingBrush(new GeometryDrawing(C("#D5E1EF"),null,new EllipseGeometry(new Point(1,1),1,1))){TileMode=TileMode.Tile,Viewport=new Rect(0,0,19,19),ViewportUnits=BrushMappingMode.Absolute,Viewbox=new Rect(0,0,19,19),ViewboxUnits=BrushMappingMode.Absolute};
  var grid=new Grid{Background=dots};grid.Children.Add(new ScrollViewer{Content=board,VerticalScrollBarVisibility=ScrollBarVisibility.Auto,HorizontalScrollBarVisibility=ScrollBarVisibility.Auto});
  var area=Box(grid,"#FBFDFF",12,1);area.BorderBrush=C(line);area.BorderThickness=new Thickness(1);
  content.Children.Add(area);shell.Children.Add(content);topologyView=new UIElement[]{controls,foot,content};BuildBrowser();
 }
 async void RefreshGraph(){
  if(busy)return;busy=true;
  try{
   var raw=await Task.Run(()=>Cli("topology -json"));
   if(previous!=raw){
    graph=json.Deserialize<Graph>(raw);
    if(graph==null||graph.nodes==null||graph.nodes.Length==0)throw new Exception("未收到拓扑信息");
    Draw();bool recovered=previous==null;previous=raw;
    if(browsing){
     DrawFileTabs();
     if(device==null||!device.online||device.route=="indirect"){ClearPath();await LoadFiles();}else if(recovered)await ReloadFiles();
    }
   }
   stamp.Text="已同步   "+DateTime.Now.ToString("HH:mm:ss");
  }catch(Exception ex){
   stamp.Text="服务未连接，请检查配置或重新启动";stamp.ToolTip=ex.Message;
   add.IsEnabled=invite.IsEnabled=false;previous=null;
   board.Children.Clear();inspect.Children.Clear();summary.Text="本机服务不可用";if(browsing){chatLoad++;navigation++;rows.Children.Clear();hint.Text="本机服务不可用";shareButton.IsEnabled=false;}
  }finally{busy=false;}
 }
 async void Launch(){
  try{
   if(!File.Exists(exe))throw new Exception("请把 MeshDesk.exe 与 mesh-daemon-windows-amd64.exe 放在同一目录。");
   if(!File.Exists(config)&&!Setup()){ExitNow();return;}
   bool live=false;
   try{await Task.Run(()=>Cli("topology -json"));live=true;}catch{}
   if(exiting)return;
   if(live)lifetime.Text="独立服务    ·    × 最小化";
   if(!live){
    var start=Command("daemon -desktop");
    start.RedirectStandardInput=true;
    var proc=ownedDaemon=Process.Start(start);
    lifetime.Text="随窗口退出    ·    × 最小化";
    stamp.Text="正在启动本机服务…";
    for(int k=0;k<35;k++){
     await Task.Delay(300);if(exiting)return;
     if(proc.HasExited)break;
     try{await Task.Run(()=>Cli("topology -json"));live=true;break;}catch{}
    }
    if(exiting)return;
   if(live)lifetime.Text="独立服务    ·    × 最小化";
   if(exiting)return;if(!live){Warn("服务启动失败，请确认端口、证书和配置。若已运行旧版服务，请先停止旧版或用其他端口新建独立节点。\n"+config);Profile();ExitNow();return;}
   }
   RefreshGraph();ticker.Tick+=(o,e)=>RefreshGraph();ticker.Start();
  }catch(Exception e){if(!exiting){Warn(e.Message);ExitNow();}}
 }
 void Render(string file){
  graph=json.Deserialize<Graph>(Cli("topology -json"));Draw();SaveFrame(file);
 }
 void SaveFrame(string file){
  shell.Measure(new Size(1240,720));shell.Arrange(new Rect(0,0,1240,720));shell.UpdateLayout();
  var target=new RenderTargetBitmap(1240,720,96,96,PixelFormats.Pbgra32);target.Render(shell);
  var png=new PngBitmapEncoder();png.Frames.Add(BitmapFrame.Create(target));
  using(var stream=File.Create(file))png.Save(stream);
 }
 [STAThread] public static int Main(string[] args){
  var app=new Application();var desk=new Desk();desk.Build();
  if(args.Length==2&&args[0]=="--prompt"){
   try{
    var view=desk.json.Deserialize<Graph>(Cli("topology -json"));
    using(var file=new FileStream(args[1],FileMode.CreateNew,FileAccess.Write))
    using(var text=new StreamWriter(file,new UTF8Encoding(false)))text.Write(ConnectionPrompt(view.self));
    return 0;
   }catch{return 1;}
  }
  if(args.Length==2&&args[0]=="--snapshot"){
   try{desk.Render(args[1]);return 0;}catch{return 1;}
  }
  if(args.Length>=2&&args[0]=="--files-snapshot"){
   app.Startup+=async (s,e)=>{
    try{
     desk.graph=desk.json.Deserialize<Graph>(Cli("topology -json"));desk.Draw();
     desk.selected=args.Length>2?args[2]:desk.graph.self;
     foreach(var v in desk.topologyView)v.Visibility=Visibility.Collapsed;
     desk.filesView.Visibility=Visibility.Visible;
     if(args.Length>3)desk.fileAgent=args[3];
     if(args.Length>4)desk.chatId=args[4];
     await desk.ReloadFiles();desk.SaveFrame(args[1]);app.Shutdown(0);
    }catch(Exception ex){Console.Error.WriteLine(ex);app.Shutdown(1);}
   };
   return app.Run();
  }
  app.SessionEnding+=(s,e)=>desk.exiting=true;desk.Loaded+=(s,e)=>desk.Launch();
  return app.Run(desk);
 }
}
