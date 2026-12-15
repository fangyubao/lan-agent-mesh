// Hold the actual clipboard only for the failure test. A second thread keeps
// it locked until both writers have returned. No clipboard data is read.
using System;
using System.Reflection;
using System.Threading;
using System.Threading.Tasks;
using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Threading;

class ClipboardTest {
 [DllImport("user32.dll")] static extern bool OpenClipboard(IntPtr hwnd);
 [DllImport("user32.dll")] static extern bool CloseClipboard();
 [DllImport("user32.dll")] static extern uint GetClipboardSequenceNumber();
 static void Check(bool ok,string what){if(!ok)throw new Exception(what);}
 static Type desk;
 static Task<bool> Invoke(string name,object writer,Func<bool> current){
  var method=desk.GetMethod(name,BindingFlags.Static|BindingFlags.NonPublic);
  return (Task<bool>)method.Invoke(null,new object[]{writer,current});
 }
 static async Task CheckDialog(){
  // Drive the real WPF controls while the test thread still owns the lock.
  var owner=(Window)Activator.CreateInstance(desk,true);
  var panel=new StackPanel();
  var window=new Window{Content=panel,ShowActivated=false,ShowInTaskbar=false,
      Width=350,Height=240,WindowStartupLocation=WindowStartupLocation.Manual,Left=-20000,Top=-20000};
  try{
   var field=new TextBox{Text="mesh1.测试邀请串",IsReadOnly=true};
   var status=new TextBlock();
   panel.Children.Add(field);panel.Children.Add(status);
   desk.GetMethod("CopyControls",BindingFlags.Instance|BindingFlags.NonPublic)
    .Invoke(owner,new object[]{window,panel,field,status,"复制邀请串","已复制",false,true});
   var button=(Button)panel.Children[2];
   window.Show();
   button.RaiseEvent(new RoutedEventArgs(Button.ClickEvent));
   for(int i=0;i<60&&!button.IsEnabled;i++)await Task.Delay(60);
   Check(window.IsVisible&&field.SelectedText=="mesh1.测试邀请串"&&field.Text==field.SelectedText,
         "invite must stay open, unchanged and selected");
   Check(button.IsEnabled&&(string)button.Content=="重试复制"&&status.Text.Contains("剪贴板"),
         "missing retry fallback");
   Console.WriteLine("PASS locked invite remains open, text selected and retry enabled");
  }finally{window.Close();}
 }
 static async Task Locked(){
  using(var ready=new ManualResetEvent(false))
  using(var release=new ManualResetEvent(false)){
   bool locked=false;
   var worker=new Thread(()=>{
    locked=OpenClipboard(IntPtr.Zero);
    ready.Set();
    release.WaitOne();
    if(locked)CloseClipboard();
   });
   worker.Start();
   try{
    Check(ready.WaitOne(2500)&&locked,"test skipped: another application owns the clipboard");
    uint version=GetClipboardSequenceNumber();
    bool reproduced=false;
    try{Clipboard.SetText("test");}
    catch(ExternalException ex){reproduced=(uint)ex.ErrorCode==0x800401D0u;}
    Check(reproduced,"expected original CLIPBRD_E_CANT_OPEN");
    Console.WriteLine("PASS reproduced original WPF 0x800401D0");
    bool current=true;
    var pending=Invoke("WriteClipboard","test",()=>current);
    Check(!pending.IsCompleted,"busy clipboard should yield");
    current=false;
    Check(!await pending,"reported success under lock");
    await CheckDialog();
    Check(GetClipboardSequenceNumber()==version,"clipboard changed");
   }finally{release.Set();worker.Join();}
  }
 }
 static void Busy(){throw new COMException("test",unchecked((int)0x800401D0));}
 static async Task Run(){
  await Locked();
  int tries=0;
  Action write=()=>{if(++tries<4)Busy();};
  Check(await Invoke("RetryCopy",write,()=>true)&&tries==4,"short contention");
  var pending=Invoke("RetryCopy",(Action)Busy,()=>true);
  await Task.Delay(50);
  Check(!pending.IsCompleted,"retry blocked the UI");
  Check(!await pending,"timeout should enable manual copy");
  tries=0;
  bool valid=true;
  write=()=>{tries++;Busy();};
  pending=Invoke("RetryCopy",write,()=>valid);
  valid=false;
  Check(!await pending&&tries==1,"stale write after cancellation");
  Console.WriteLine("PASS real lock, short contention, timeout, cancellation and dispatcher response");
 }
 [STAThread] static int Main(string[] args){
  desk=Assembly.LoadFrom(args[0]).GetType("Desk",true);
  var dispatcher=Dispatcher.CurrentDispatcher;
  SynchronizationContext.SetSynchronizationContext(new DispatcherSynchronizationContext(dispatcher));
  int result=1;
  dispatcher.BeginInvoke(new Action(async ()=>{
   try{await Run();result=0;}catch(Exception e){Console.Error.WriteLine(e);}
   finally{dispatcher.InvokeShutdown();}
  }));
  Dispatcher.Run();
  return result;
 }
}
